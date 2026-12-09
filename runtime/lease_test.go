package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/jiawei666/egent/storage/sqlite/repository"
)

// newLeaseTestManager 创建带会话占用仓储的 Runtime，模拟一个 egent 进程。
func newLeaseTestManager(
	t *testing.T,
	sessions domain.SessionRepository,
	leases domain.SessionLeaseRepository,
	model domain.LLM,
) *Manager {
	t.Helper()
	manager := NewManagerWithRepositories(sessions, nil, nil, leases, nil, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, model),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	return manager
}

// TestStartTurnRejectsSessionOccupiedByAnotherProcess 验证另一个进程跑轮次时拒绝启动。
func TestStartTurnRejectsSessionOccupiedByAnotherProcess(t *testing.T) {
	db := openRuntimePersistenceDB(t)
	location := time.UTC
	sessions := repository.NewSessionStore(db, location)
	leases := repository.NewSessionLeaseStore(db, location)

	blocking := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "first done",
	}
	owner := newLeaseTestManager(t, sessions, leases, blocking)
	if _, err := owner.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "session-lease",
		AgentType: domain.AgentTypeMain,
	}); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	handle, err := owner.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-lease",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(owner) error = %v", err)
	}
	select {
	case <-blocking.started:
	case <-time.After(2 * time.Second):
		t.Fatal("owner model did not start")
	}

	other := newLeaseTestManager(t, sessions, leases, fakeLLM{})
	_, err = other.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-lease",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("second")},
		},
	})
	if !errors.Is(err, apperrors.ErrRuntimeSessionOccupied) {
		t.Fatalf("StartTurn(other) error = %v, want ErrRuntimeSessionOccupied", err)
	}
	// 被拒绝的启动不能消耗轮次序号或写入输入消息。
	if sequence, err := sessions.NextTurnSequence(
		context.Background(),
		"session-lease",
	); err != nil {
		t.Fatalf("NextTurnSequence() error = %v", err)
	} else if sequence != 2 {
		t.Fatalf("turn sequence = %d, want 2 after one real turn", sequence)
	}

	occupancy, err := other.SessionOccupancy(context.Background(), "session-lease")
	if err != nil {
		t.Fatalf("SessionOccupancy() error = %v", err)
	}
	if !occupancy.Held || occupancy.PID == 0 {
		t.Fatalf("occupancy = %#v, want held by another process", occupancy)
	}
	snapshot, err := other.LoadSession(context.Background(), "session-lease")
	if err != nil {
		t.Fatalf("LoadSession() error = %v", err)
	}
	if !snapshot.Occupancy.Held {
		t.Fatalf("snapshot occupancy = %#v, want held", snapshot.Occupancy)
	}

	close(blocking.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("owner Wait() error = %v", err)
	}
	// 占用是进程级的：轮次结束不等于放手，跑过这个会话的进程继续持有它。
	if occupancy, err := other.SessionOccupancy(
		context.Background(),
		"session-lease",
	); err != nil {
		t.Fatalf("SessionOccupancy() after turn error = %v", err)
	} else if !occupancy.Held {
		t.Fatalf("occupancy = %#v, want the lease to outlive the turn", occupancy)
	}

	// 持有进程退出后占用才释放，其他进程这时才能接管。
	if err := owner.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}

	// 占用释放后其他进程可以继续驱动同一个会话。
	if _, err := other.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-lease",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("second")},
		},
	}); err != nil {
		t.Fatalf("StartTurn(other) after release error = %v", err)
	}
}

// TestSessionOccupancyIgnoresStaleLease 验证心跳过期的占用不算被占用。
func TestSessionOccupancyIgnoresStaleLease(t *testing.T) {
	db := openRuntimePersistenceDB(t)
	location := time.UTC
	leases := repository.NewSessionLeaseStore(db, location)
	manager := NewManagerWithRepositories(nil, nil, nil, leases, nil, nil)

	staleAt := time.Now().Add(-2 * leaseStaleAfter)
	if err := leases.Acquire(context.Background(), domain.SessionLease{
		SessionID:   "session-stale",
		Owner:       "other-process",
		PID:         4242,
		AcquiredAt:  staleAt,
		HeartbeatAt: staleAt,
	}, staleAt.Add(-leaseStaleAfter)); err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}

	occupancy, err := manager.SessionOccupancy(context.Background(), "session-stale")
	if err != nil {
		t.Fatalf("SessionOccupancy() error = %v", err)
	}
	if occupancy.Held {
		t.Fatalf("occupancy = %#v, want stale lease ignored", occupancy)
	}
}

// requireLeaseReleased 断言占用行已经删除，不等待心跳过期。
func requireLeaseReleased(
	t *testing.T,
	leases domain.SessionLeaseRepository,
	sessionID string,
) {
	t.Helper()
	if _, err := leases.Get(
		context.Background(),
		sessionID,
	); !errors.Is(err, apperrors.ErrStorageNotFound) {
		t.Fatalf("Get(%s) error = %v, want released", sessionID, err)
	}
}

// TestStartTurnRejectsSecondTurnInSameProcess 验证同一会话进程内只允许一个轮次。
//
// 拿不到名额直接报错，由调用方决定怎么提示；Runtime 既不排队也不改义成插话。
func TestStartTurnRejectsSecondTurnInSameProcess(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "done",
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, model),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-serial", domain.AgentTypeMain)
	first, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-serial",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("first")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(first) error = %v", err)
	}
	select {
	case <-model.started:
	case <-time.After(2 * time.Second):
		t.Fatal("model did not start")
	}

	_, err = manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-serial",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("second")},
		},
	})
	if !errors.Is(err, apperrors.ErrRuntimeSessionBusy) {
		t.Fatalf("StartTurn(second) error = %v, want ErrRuntimeSessionBusy", err)
	}
	if count, err := manager.TurnCount(context.Background(), "session-serial"); err != nil {
		t.Fatalf("TurnCount() error = %v", err)
	} else if count != 1 {
		t.Fatalf("turn count = %d, want 1 after a rejected start", count)
	}

	close(model.release)
	if _, err := first.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait() error = %v", err)
	}
	// 轮次结束后名额归还原，可以继续下一轮。
	if _, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-serial",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("third")},
		},
	}); err != nil {
		t.Fatalf("StartTurn(third) error = %v", err)
	}
}

// TestHoldSessionBlocksOtherProcess 验证"打开会话"也算占用。
//
// 展示中的会话由本进程长期持有，另一个进程打开时应当看到占用，轮次结束后
// 也不能把占用放掉。
func TestHoldSessionBlocksOtherProcess(t *testing.T) {
	db := openRuntimePersistenceDB(t)
	location := time.UTC
	sessions := repository.NewSessionStore(db, location)
	leases := repository.NewSessionLeaseStore(db, location)
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "done",
	}
	viewer := newLeaseTestManager(t, sessions, leases, model)
	if _, err := viewer.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "session-held",
		AgentType: domain.AgentTypeMain,
	}); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	if err := viewer.HoldSession(context.Background(), "session-held"); err != nil {
		t.Fatalf("HoldSession() error = %v", err)
	}

	other := newLeaseTestManager(t, sessions, leases, fakeLLM{})
	snapshot, err := other.LoadSession(context.Background(), "session-held")
	if err != nil {
		t.Fatalf("LoadSession() error = %v", err)
	}
	if !snapshot.Occupancy.Held || snapshot.Occupancy.PID == 0 {
		t.Fatalf("occupancy = %#v, want held by the viewer", snapshot.Occupancy)
	}
	if _, err := other.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-held",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	}); !errors.Is(err, apperrors.ErrRuntimeSessionOccupied) {
		t.Fatalf("StartTurn(other) error = %v, want ErrRuntimeSessionOccupied", err)
	}
	if err := other.HoldSession(context.Background(), "session-held"); !errors.Is(
		err,
		apperrors.ErrRuntimeSessionOccupied,
	) {
		t.Fatalf("HoldSession(other) error = %v, want ErrRuntimeSessionOccupied", err)
	}

	// 持有者自己跑一轮不会顶掉占用：轮次结束后仍然算被占。
	handle, err := viewer.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-held",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("own turn")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(viewer) error = %v", err)
	}
	select {
	case <-model.started:
	case <-time.After(2 * time.Second):
		t.Fatal("viewer model did not start")
	}
	close(model.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if occupancy, err := other.SessionOccupancy(
		context.Background(),
		"session-held",
	); err != nil {
		t.Fatalf("SessionOccupancy() error = %v", err)
	} else if !occupancy.Held {
		t.Fatalf("occupancy = %#v, want the hold to outlive the turn", occupancy)
	}

	// 持有进程退出后占用才释放，其他进程这时才能接管。
	if err := viewer.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	requireLeaseReleased(t, leases, "session-held")
	if occupancy, err := other.SessionOccupancy(
		context.Background(),
		"session-held",
	); err != nil {
		t.Fatalf("SessionOccupancy() error = %v", err)
	} else if occupancy.Held {
		t.Fatalf("occupancy = %#v, want released", occupancy)
	}
	if _, err := other.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-held",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("now mine")},
		},
	}); err != nil {
		t.Fatalf("StartTurn(other) error = %v", err)
	}
}

// TestSessionLeaseHeldUntilShutdown 验证占用跟着进程走：只是打开过会话就持有，
// 切走、轮次结束都不释放，进程退出时才同步删除，不必等心跳过期。
func TestSessionLeaseHeldUntilShutdown(t *testing.T) {
	db := openRuntimePersistenceDB(t)
	location := time.UTC
	sessions := repository.NewSessionStore(db, location)
	leases := repository.NewSessionLeaseStore(db, location)

	viewer := newLeaseTestManager(t, sessions, leases, fakeLLM{})
	if _, err := viewer.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "session-exit",
		AgentType: domain.AgentTypeMain,
	}); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	if err := viewer.HoldSession(context.Background(), "session-exit"); err != nil {
		t.Fatalf("HoldSession() error = %v", err)
	}

	other := newLeaseTestManager(t, sessions, leases, fakeLLM{})
	if occupancy, err := other.SessionOccupancy(
		context.Background(),
		"session-exit",
	); err != nil {
		t.Fatalf("SessionOccupancy() error = %v", err)
	} else if !occupancy.Held {
		t.Fatalf("occupancy = %#v, want held", occupancy)
	}

	if err := viewer.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	requireLeaseReleased(t, leases, "session-exit")
	if occupancy, err := other.SessionOccupancy(
		context.Background(),
		"session-exit",
	); err != nil {
		t.Fatalf("SessionOccupancy() after shutdown error = %v", err)
	} else if occupancy.Held {
		t.Fatalf("occupancy = %#v, want released", occupancy)
	}
}

// TestShutdownCancelsRunningTurnAndReleasesLease 验证退出收尾：取消运行中的
// 轮次，并在返回前删除占用行，让下一个进程立刻可以接管。
func TestShutdownCancelsRunningTurnAndReleasesLease(t *testing.T) {
	db := openRuntimePersistenceDB(t)
	location := time.UTC
	sessions := repository.NewSessionStore(db, location)
	leases := repository.NewSessionLeaseStore(db, location)
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "unfinished",
	}

	owner := newLeaseTestManager(t, sessions, leases, model)
	if _, err := owner.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "session-shutdown",
		AgentType: domain.AgentTypeMain,
	}); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	handle, err := owner.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-shutdown",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("long task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	select {
	case <-model.started:
	case <-time.After(2 * time.Second):
		t.Fatal("model did not start")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := owner.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	if status := handle.Status(); status != TurnCanceled {
		t.Fatalf("turn status = %v, want canceled", status)
	}
	requireLeaseReleased(t, leases, "session-shutdown")

	// 占用已释放，另一个进程可以马上接手同一个会话。
	other := newLeaseTestManager(t, sessions, leases, fakeLLM{})
	if _, err := other.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-shutdown",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("restart")},
		},
	}); err != nil {
		t.Fatalf("StartTurn(other) error = %v", err)
	}
}
