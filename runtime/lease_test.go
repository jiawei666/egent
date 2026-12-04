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
	manager := NewManagerWithRepositories(sessions, nil, nil, leases)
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
	waitForLeaseRelease(t, leases, "session-lease")

	occupancy, err = other.SessionOccupancy(context.Background(), "session-lease")
	if err != nil {
		t.Fatalf("SessionOccupancy() after release error = %v", err)
	}
	if occupancy.Held {
		t.Fatalf("occupancy = %#v, want released", occupancy)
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
	manager := NewManagerWithRepositories(nil, nil, nil, leases)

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

// waitForLeaseRelease 等待轮次收尾后占用被释放。
func waitForLeaseRelease(
	t *testing.T,
	leases domain.SessionLeaseRepository,
	sessionID string,
) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, err := leases.Get(context.Background(), sessionID)
		if errors.Is(err, apperrors.ErrStorageNotFound) {
			return
		}
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("session lease %s was not released", sessionID)
		}
		time.Sleep(10 * time.Millisecond)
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

	// 切走（释放持有）之后其他进程才能接管。
	if err := viewer.ReleaseSession(context.Background(), "session-held"); err != nil {
		t.Fatalf("ReleaseSession() error = %v", err)
	}
	waitForLeaseRelease(t, leases, "session-held")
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
