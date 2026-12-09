package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
)

// newSessionListTestManager 创建注册了主 Agent 且带内存仓储的 Runtime。
func newSessionListTestManager(t *testing.T) (*Manager, *fakeSessionRepository) {
	t.Helper()
	repository := &fakeSessionRepository{}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	tools := newSessionTestRegistry(t, "read")
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newSessionTestAgent(t, newSessionHistoryLLM(), tools),
		Tools: tools,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	return manager, repository
}

// TestCreateSessionStoresWorkingDir 验证创建会话时保存工作目录快照。
func TestCreateSessionStoresWorkingDir(t *testing.T) {
	manager, repository := newSessionListTestManager(t)
	created, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:         "session-dir",
		Title:      "dir",
		AgentType:  domain.AgentTypeMain,
		WorkingDir: "  /work/alpha  ",
	})
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	if created.WorkingDir != "/work/alpha" {
		t.Fatalf("created working dir = %q, want /work/alpha", created.WorkingDir)
	}

	stored, err := repository.Get(context.Background(), "session-dir")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.WorkingDir != "/work/alpha" {
		t.Fatalf("stored working dir = %q, want /work/alpha", stored.WorkingDir)
	}
}

// TestSessionWorkingDirectoryFollowsSession 验证轮次使用会话记录的工作目录。
func TestSessionWorkingDirectoryFollowsSession(t *testing.T) {
	manager, repository := newSessionListTestManager(t)
	repository.sessions = map[string]domain.Session{
		"session-dir": {
			ID:         "session-dir",
			AgentType:  domain.AgentTypeMain,
			WorkingDir: "/work/alpha",
		},
	}
	if err := manager.requireSession(context.Background(), "session-dir"); err != nil {
		t.Fatalf("requireSession() error = %v", err)
	}
	if got := manager.sessionWorkingDirectory("session-dir"); got != "/work/alpha" {
		t.Fatalf("working dir = %q, want /work/alpha", got)
	}

	// 没有持久化记录的会话回退为空，由工具使用默认根目录。
	if got := manager.sessionWorkingDirectory("missing"); got != "" {
		t.Fatalf("working dir for unknown session = %q, want empty", got)
	}
}

// TestListSessionEntriesReportsRunningTurn 验证会话列表带上本进程运行中的轮次。
//
// 列表状态是会话切换器判断"哪些会话在跑"的唯一来源，必须同时给出轮次标识，
// 让切进去的界面能直接取消或排队。
func TestListSessionEntriesReportsRunningTurn(t *testing.T) {
	t.Parallel()

	repository := &fakeSessionRepository{}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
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
	createRuntimeTestSession(t, manager, "session-running", domain.AgentTypeMain)
	createRuntimeTestSession(t, manager, "session-idle", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-running",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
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

	entries, err := manager.ListSessionEntries(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListSessionEntries() error = %v", err)
	}
	byID := make(map[string]SessionEntry, len(entries))
	for _, entry := range entries {
		byID[entry.Session.ID] = entry
	}
	running := byID["session-running"]
	if running.Status != TurnRunning {
		t.Fatalf("running status = %q, want %q", running.Status, TurnRunning)
	}
	if running.TurnID != handle.Info().TurnID {
		t.Fatalf("running turn id = %q, want %q", running.TurnID, handle.Info().TurnID)
	}
	if running.StartedAt.IsZero() {
		t.Fatal("running started at is zero, want turn start time")
	}
	if idle := byID["session-idle"]; idle.Status != "" || idle.TurnID != "" {
		t.Fatalf("idle entry = %#v, want no turn state", idle)
	}

	close(model.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	entries, err = manager.ListSessionEntries(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListSessionEntries() after finish error = %v", err)
	}
	for _, entry := range entries {
		if entry.Session.ID != "session-running" {
			continue
		}
		if entry.Status != TurnCompleted || entry.TurnID != "" {
			t.Fatalf("finished entry = %#v, want completed without turn id", entry)
		}
	}
}

// TestCloseSessionHidesItFromList 验证关闭会话后它不再出现在可切换列表里。
func TestCloseSessionHidesItFromList(t *testing.T) {
	t.Parallel()

	manager, repository := newSessionListTestManager(t)
	createRuntimeTestSession(t, manager, "session-keep", domain.AgentTypeMain)
	createRuntimeTestSession(t, manager, "session-close", domain.AgentTypeMain)

	if err := manager.CloseSession(context.Background(), "session-close"); err != nil {
		t.Fatalf("CloseSession() error = %v", err)
	}
	closed, err := repository.Get(context.Background(), "session-close")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if closed.ClosedAt.IsZero() {
		t.Fatal("closed at is zero, want close timestamp")
	}

	entries, err := manager.ListSessionEntries(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListSessionEntries() error = %v", err)
	}
	for _, entry := range entries {
		if entry.Session.ID == "session-close" {
			t.Fatalf("entries = %#v, want closed session hidden", entries)
		}
	}
	if len(entries) != 1 || entries[0].Session.ID != "session-keep" {
		t.Fatalf("entries = %#v, want only the open session", entries)
	}
}

// TestCloseSessionCancelsRunningTurn 验证关闭会话会停掉它的运行中轮次。
func TestCloseSessionCancelsRunningTurn(t *testing.T) {
	repository := &fakeSessionRepository{}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "late answer",
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, model),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-running", domain.AgentTypeMain)
	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-running",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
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

	if err := manager.CloseSession(context.Background(), "session-running"); err != nil {
		t.Fatalf("CloseSession() error = %v", err)
	}
	// 被取消的轮次按设计返回 context.Canceled，终态仍要从 outcome 取。
	outcome, err := handle.Wait(context.Background())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait() error = %v, want context.Canceled", err)
	}
	if outcome.Status != TurnCanceled {
		t.Fatalf("outcome status = %q, want %q", outcome.Status, TurnCanceled)
	}
}
