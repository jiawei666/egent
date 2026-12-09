package runtime

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// fakeLLM 是 Runtime 测试使用的固定文本模型。
type fakeLLM struct{}

// Generate 返回固定文本响应。
func (fakeLLM) Generate(
	context.Context,
	domain.LLMRequest,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{
		Message: domain.Message{
			ID:   "assistant-1",
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: "done"},
			},
		},
		StopReason: domain.LLMStopReasonEndTurn,
	}, nil
}

// Stream 返回错误，测试只走非流式路径。
func (fakeLLM) Stream(
	context.Context,
	domain.LLMRequest,
	domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, errors.New("stream should not be called")
}

// TestManagerRegistersAgents 验证 Agent 注册与重复注册校验。
func TestManagerRegistersAgents(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	testAgent := newTestAgent(t)

	if err := manager.RegisterAgent(AgentRegistration{}); err == nil {
		t.Fatal("RegisterAgent() with nil agent should fail")
	}
	if err := manager.RegisterAgent(AgentRegistration{Agent: testAgent}); err == nil {
		t.Fatal("RegisterAgent() without agent type should fail")
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); !errors.Is(
		err,
		apperrors.ErrRuntimeAgentAlreadyRegistered,
	) {
		t.Fatalf("duplicate RegisterAgent() error = %v", err)
	}
}

// TestManagerStartsTurnWithRuntimeIdentity 验证启动轮次时分配并传播 Runtime 身份。
func TestManagerStartsTurnWithRuntimeIdentity(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	testAgent := newTestAgent(t)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-1", domain.AgentTypeMain)
	subscription, err := manager.SubscribeSession(context.Background(), "session-1")
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}
	defer subscription.Close()

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-1",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}

	info := handle.Info()
	if info.TurnID == "" {
		t.Fatal("TurnID is empty")
	}
	if info.TurnSequence != 1 {
		t.Fatalf("TurnSequence = %d, want 1", info.TurnSequence)
	}
	if info.ParentTurnID != "" {
		t.Fatalf("ParentTurnID = %q, want empty", info.ParentTurnID)
	}

	events := collectTerminalSessionEvents(t, subscription)
	for _, event := range events {
		if event.Info.TurnID != info.TurnID {
			t.Fatalf("event TurnID = %q, want %q", event.Info.TurnID, info.TurnID)
		}
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	count, err := manager.TurnCount(context.Background(), "session-1")
	if err != nil {
		t.Fatalf("TurnCount() error = %v", err)
	}
	if count != 1 {
		t.Fatalf("TurnCount() = %d, want 1", count)
	}
}

// TestManagerWaitsAndTracksChildTurns 验证父子轮次关系及递归等待。
func TestManagerWaitsAndTracksChildTurns(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	testAgent := newTestAgent(t)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-1", domain.AgentTypeMain)
	// 子轮次跑在自己的会话里：同一会话在进程内只允许一个轮次。
	createRuntimeTestSession(t, manager, "session-2", domain.AgentTypeMain)

	parent, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-1",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	parentInfo := parent.Info()

	child, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID:    "session-2",
		ParentTurnID: parentInfo.TurnID,
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("child")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(child) error = %v", err)
	}
	childInfo := child.Info()
	if childInfo.ParentTurnID != parentInfo.TurnID {
		t.Fatalf(
			"child ParentTurnID = %q, want %q",
			childInfo.ParentTurnID,
			parentInfo.TurnID,
		)
	}
	if childInfo.TurnSequence != 1 {
		t.Fatalf("child TurnSequence = %d, want 1 in its own session", childInfo.TurnSequence)
	}

	if err := manager.WaitChildren(context.Background(), parentInfo.TurnID); err != nil {
		t.Fatalf("WaitChildren() error = %v", err)
	}

	outcome, err := child.Wait(context.Background())
	if err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}
	if outcome.Status != TurnCompleted {
		t.Fatalf("child status = %q, want %q", outcome.Status, TurnCompleted)
	}
	if outcome.Result == nil || messageText(outcome.Result.Message) != "done" {
		t.Fatalf("child result = %#v", outcome.Result)
	}

	if _, err := parent.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
}

// TestManagerRejectsUnknownAgent 验证启动未注册 Agent 时返回明确错误。
func TestManagerRejectsUnknownAgent(t *testing.T) {
	t.Parallel()

	manager := NewManagerWithRepositories(&fakeSessionRepository{
		sessions: map[string]domain.Session{
			"session-1": {
				ID:        "session-1",
				AgentType: "missing",
			},
		},
	}, nil, nil,
		nil,
		nil,
		nil,
	)
	_, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-1",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	})
	if !errors.Is(err, apperrors.ErrRuntimeAgentNotFound) {
		t.Fatalf("StartTurn() error = %v, want ErrRuntimeAgentNotFound", err)
	}
}

// TestTurnHandleSettlesWhileEventsAreSubscribed 验证订阅事件不会阻塞轮次结算。
func TestTurnHandleSettlesWhileEventsAreSubscribed(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	testAgent := newTestAgent(t)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-1", domain.AgentTypeMain)
	subscription, err := manager.SubscribeSession(context.Background(), "session-1")
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}
	defer subscription.Close()

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-1",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}

	collectTerminalSessionEvents(t, subscription)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	outcome, err := handle.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if outcome.Status != TurnCompleted {
		t.Fatalf("turn status = %q, want %q", outcome.Status, TurnCompleted)
	}
}

// TestManagerCancelSettlesTurnImmediately 验证取消轮次会立即结算为取消状态。
func TestManagerCancelSettlesTurnImmediately(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "should not be used",
	}
	testAgent := newRuntimeTestAgent(t, model)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-cancel", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-cancel",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("wait forever")},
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

	if err := manager.CancelTurn(context.Background(), handle.Info().TurnID); err != nil {
		t.Fatalf("CancelTurn() error = %v", err)
	}
	if status := handle.Status(); status != TurnCanceled {
		t.Fatalf("status = %q, want %q", status, TurnCanceled)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	outcome, err := handle.Wait(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait() error = %v, want context.Canceled", err)
	}
	if outcome.Status != TurnCanceled {
		t.Fatalf("outcome status = %q, want %q", outcome.Status, TurnCanceled)
	}
}

// TestManagerLoadsAndPersistsMessages 验证历史加载、输入追加和结果记录。
func TestManagerLoadsAndPersistsMessages(t *testing.T) {
	t.Parallel()

	sessions := &fakeSessionRepository{
		sessions: map[string]domain.Session{
			"session-messages": {
				ID:        "session-messages",
				AgentType: domain.AgentTypeMain,
				TurnCount: 1,
			},
		},
	}
	messages := &fakeMessageRepository{
		messages: []domain.Message{
			{
				ID:           "old",
				SessionID:    "session-messages",
				TurnID:       "turn-old",
				TurnSequence: 1,
				Sequence:     1,
				Role:         domain.RoleUser,
				Parts:        []domain.ContentPart{domain.TextPart{Text: "previous question"}},
			},
		},
	}
	compactions := &fakeCompactionRepository{}
	manager := NewManagerWithRepositories(sessions, messages, compactions, nil, nil, nil)
	testAgent := newTestAgentWithMessages(t, messages)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-messages",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("new question")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	if len(messages.appended) != 2 {
		t.Fatalf("appended messages = %d, want input and final", len(messages.appended))
	}
	if got := messageText(messages.appended[0]); got != "new question" {
		t.Fatalf("first appended message = %q, want new question", got)
	}
	if messages.appended[0].TurnSequence != 2 {
		t.Fatalf(
			"input turn sequence = %d, want 2",
			messages.appended[0].TurnSequence,
		)
	}
	if got := messageText(messages.appended[1]); got != "done" {
		t.Fatalf("final appended message = %q, want done", got)
	}
	if messages.appended[1].TurnSequence != 2 {
		t.Fatalf(
			"final turn sequence = %d, want 2",
			messages.appended[1].TurnSequence,
		)
	}
	surface, err := manager.loadVisibleMessages(context.Background(), "session-messages")
	if err != nil {
		t.Fatalf("loadVisibleMessages() error = %v", err)
	}
	if len(surface) != 3 {
		t.Fatalf("surface messages = %d, want old, new, and final", len(surface))
	}
}

// TestManagerRequiresCreatedSessionWithRepositories 验证持久化模式下会话必须预先创建。
func TestManagerRequiresCreatedSessionWithRepositories(t *testing.T) {
	t.Parallel()

	manager := NewManagerWithRepositories(
		&fakeSessionRepository{},
		&fakeMessageRepository{},
		&fakeCompactionRepository{},
		nil,
		nil,
		nil,
	)
	testAgent := newTestAgent(t)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}

	_, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-missing",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	})
	if !errors.Is(err, apperrors.ErrStorageNotFound) {
		t.Fatalf("StartTurn() error = %v, want ErrStorageNotFound", err)
	}
}

// TestManagerListsAndLoadsSessions 验证恢复界面所需的会话列表和原始历史。
func TestManagerListsAndLoadsSessions(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	sessions := &fakeSessionRepository{sessions: map[string]domain.Session{
		"session-old": {
			ID:        "session-old",
			Title:     "older",
			CreatedAt: now.Add(-2 * time.Hour),
			UpdatedAt: now.Add(-time.Hour),
		},
		"session-new": {
			ID:        "session-new",
			Title:     "newer",
			CreatedAt: now.Add(-time.Hour),
			UpdatedAt: now,
		},
	}}
	messages := &fakeMessageRepository{messages: []domain.Message{
		{
			ID:        "history-user",
			SessionID: "session-new",
			Sequence:  1,
			Role:      domain.RoleUser,
			Parts:     []domain.ContentPart{domain.TextPart{Text: "previous"}},
		},
	}}
	manager := NewManagerWithRepositories(
		sessions,
		messages,
		&fakeCompactionRepository{},
		nil,
		nil,
		nil,
	)

	listed, err := manager.ListSessionEntries(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListSessionEntries() error = %v", err)
	}
	if len(listed) != 1 || listed[0].Session.ID != "session-new" {
		t.Fatalf("ListSessionEntries() = %#v, want newest session", listed)
	}

	snapshot, err := manager.LoadSession(context.Background(), "session-new")
	if err != nil {
		t.Fatalf("LoadSession() error = %v", err)
	}
	if snapshot.Session.Title != "newer" {
		t.Fatalf("snapshot title = %q, want newer", snapshot.Session.Title)
	}
	if len(snapshot.Messages) != 1 ||
		messageText(snapshot.Messages[0]) != "previous" {
		t.Fatalf("snapshot messages = %#v, want persisted history", snapshot.Messages)
	}
}

// fakeSessionRepository 是内存会话仓储。
type fakeSessionRepository struct {
	// mu 保护并发轮次对会话表的读写。
	mu sync.Mutex
	// sessions 按标识保存会话。
	sessions map[string]domain.Session
}

// Create 保存新会话并拒绝重复标识。
func (s *fakeSessionRepository) Create(
	_ context.Context,
	session *domain.Session,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = make(map[string]domain.Session)
	}
	if _, exists := s.sessions[session.ID]; exists {
		return errors.New("session already exists")
	}
	s.sessions[session.ID] = *session
	return nil
}

// SaveContextAnchor 记录会话的用量锚。
func (s *fakeSessionRepository) SaveContextAnchor(
	_ context.Context,
	sessionID string,
	anchor domain.ContextAnchor,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[sessionID]
	if !ok {
		return errors.New("session not found")
	}
	session.ContextAnchor = anchor
	s.sessions[sessionID] = session
	return nil
}

// Get 按标识读取会话。
func (s *fakeSessionRepository) Get(
	_ context.Context,
	sessionID string,
) (*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, exists := s.sessions[sessionID]
	if !exists {
		return nil, apperrors.ErrStorageNotFound
	}
	return &session, nil
}

// List 按最近更新时间倒序返回会话。
func (s *fakeSessionRepository) List(
	_ context.Context,
	limit int,
) ([]domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := make([]domain.Session, 0, len(s.sessions))
	for _, session := range s.sessions {
		sessions = append(sessions, session)
	}
	sort.Slice(sessions, func(left, right int) bool {
		if sessions[left].UpdatedAt.Equal(sessions[right].UpdatedAt) {
			return sessions[left].CreatedAt.After(sessions[right].CreatedAt)
		}
		return sessions[left].UpdatedAt.After(sessions[right].UpdatedAt)
	})
	if limit > 0 && len(sessions) > limit {
		sessions = sessions[:limit]
	}
	return sessions, nil
}

// ListChildren 按创建时间返回父会话下尚未关闭的子会话。
func (s *fakeSessionRepository) ListChildren(
	_ context.Context,
	parentSessionID string,
) ([]domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	children := make([]domain.Session, 0, len(s.sessions))
	for _, session := range s.sessions {
		if session.ParentSessionID != parentSessionID ||
			!session.ClosedAt.IsZero() {
			continue
		}
		children = append(children, session)
	}
	sort.SliceStable(children, func(left, right int) bool {
		if children[left].CreatedAt.Equal(children[right].CreatedAt) {
			return children[left].ID < children[right].ID
		}
		return children[left].CreatedAt.Before(children[right].CreatedAt)
	})
	return children, nil
}

// Close 标记会话关闭并保留第一次关闭时间。
func (s *fakeSessionRepository) Close(
	_ context.Context,
	sessionID string,
	closedAt time.Time,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, exists := s.sessions[sessionID]
	if !exists {
		return apperrors.ErrStorageNotFound
	}
	if session.ClosedAt.IsZero() {
		session.ClosedAt = closedAt
		s.sessions[sessionID] = session
	}
	return nil
}

// NextTurnSequence 递增并返回会话轮次序号。
func (s *fakeSessionRepository) NextTurnSequence(
	_ context.Context,
	sessionID string,
) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, exists := s.sessions[sessionID]
	if !exists {
		return 0, apperrors.ErrStorageNotFound
	}
	session.TurnCount++
	s.sessions[sessionID] = session
	return session.TurnCount, nil
}

// fakeMessageRepository 是内存消息仓储。
type fakeMessageRepository struct {
	// mu 保护并发轮次对消息表的读写。
	mu sync.Mutex
	// messages 是已保存的全部消息。
	messages []domain.Message
	// appended 记录每次追加的消息。
	appended []domain.Message
}

// Append 为消息补标识和序号并保存。
func (s *fakeMessageRepository) Append(
	_ context.Context,
	messages []domain.Message,
) ([]domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	assigned := cloneTestMessages(messages)
	for index := range assigned {
		if assigned[index].ID == "" {
			assigned[index].ID = "message"
		}
		assigned[index].Sequence = int64(len(s.messages) + index + 1)
	}
	s.messages = append(s.messages, cloneTestMessages(assigned)...)
	s.appended = append(s.appended, cloneTestMessages(assigned)...)
	return assigned, nil
}

// List 返回保存消息的副本。
func (s *fakeMessageRepository) List(
	_ context.Context,
	_ string,
) ([]domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneTestMessages(s.messages), nil
}

// fakeCompactionRepository 是内存压缩检查点仓储。
type fakeCompactionRepository struct {
	// compactions 保存已经追加的检查点。
	compactions []domain.ContextCompaction
}

// Append 保存压缩检查点。
func (s *fakeCompactionRepository) Append(
	_ context.Context,
	compaction domain.ContextCompaction,
) error {
	s.compactions = append(s.compactions, compaction)
	return nil
}

// List 返回压缩检查点副本。
func (s *fakeCompactionRepository) List(
	_ context.Context,
	_ string,
) ([]domain.ContextCompaction, error) {
	return append([]domain.ContextCompaction(nil), s.compactions...), nil
}

// cloneTestMessages 复制消息切片及分段切片。
func cloneTestMessages(messages []domain.Message) []domain.Message {
	cloned := make([]domain.Message, len(messages))
	for index, message := range messages {
		message.Parts = append([]domain.ContentPart(nil), message.Parts...)
		cloned[index] = message
	}
	return cloned
}

// messageWithText 构造指定标识的文本消息。
func messageWithText(id, text string) domain.Message {
	return domain.Message{
		ID:   id,
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: text},
		},
	}
}

// newTestAgent 创建不使用消息仓储的测试 Agent。
func newTestAgent(t *testing.T) *agent.ReActAgent {
	t.Helper()
	return newTestAgentWithMessages(t, nil)
}

// createRuntimeTestSession 为内存 Runtime 测试创建绑定 Agent 类型的会话。
func createRuntimeTestSession(
	t *testing.T,
	manager *Manager,
	sessionID string,
	agentType domain.AgentType,
) {
	t.Helper()
	if _, err := manager.CreateSession(
		context.Background(),
		CreateSessionRequest{
			ID:        sessionID,
			AgentType: agentType,
		},
	); err != nil {
		t.Fatalf("CreateSession(%s) error = %v", sessionID, err)
	}
}

// newTestAgentWithMessages 创建绑定指定消息仓储的测试 Agent。
func newTestAgentWithMessages(
	t *testing.T,
	messages domain.MessageRepository,
) *agent.ReActAgent {
	t.Helper()
	testAgent, err := agent.NewReActAgent(agent.ReActConfig{
		Model:             fakeLLM{},
		ContextManager:    newRuntimeContextManager(t),
		MessageRepository: messages,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	return testAgent
}

// newRuntimeContextManager 创建 Runtime 测试使用的上下文管理器。
func newRuntimeContextManager(t *testing.T) *contextmgr.Manager {
	t.Helper()
	manager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   1_000_000,
			MaxOutputTokens: 64_000,
		},
	})
	if err != nil {
		t.Fatalf("contextmgr.NewManager() error = %v", err)
	}
	return manager
}

// userMessage 构造一条带文本的用户消息。
func userMessage(text string) domain.Message {
	return domain.Message{
		ID:   "user-1",
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: text},
		},
	}
}

// messageText 拼接消息中的文本分段。
func messageText(message domain.Message) string {
	var text string
	for _, part := range message.Parts {
		if value, ok := part.(domain.TextPart); ok {
			text += value.Text
		}
	}
	return text
}
