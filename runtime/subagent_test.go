package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/jiawei666/egent/storage/sqlite/repository"
)

// TestSubagentStartsChildWithoutAutomaticResultDelivery 验证子 Agent 使用独立会话，
// 且轮次结束后 Runtime 不再自动把终态结果塞回父轮次。
func TestSubagentStartsChildWithoutAutomaticResultDelivery(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	parentModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "parent done",
	}
	parent := newRuntimeTestAgent(t, parentModel)
	child := newRuntimeTestAgent(t, fakeLLM{})
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: child,
	}); err != nil {
		t.Fatalf("RegisterAgent(child) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: parent,
	}); err != nil {
		t.Fatalf("RegisterAgent(parent) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent-session", domain.AgentTypeMain)

	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent-session",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	select {
	case <-parentModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("parent model did not start")
	}

	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	if childHandle.Info().ParentTurnID != parentHandle.Info().TurnID {
		t.Fatalf(
			"child ParentTurnID = %q, want %q",
			childHandle.Info().ParentTurnID,
			parentHandle.Info().TurnID,
		)
	}
	if childHandle.Info().SessionID == parentHandle.Info().SessionID {
		t.Fatal("child should use its own session")
	}

	if _, err := childHandle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}

	if parentHandle.inbox.HasNextStep() {
		t.Fatal("subagent result must not be auto-delivered to the parent")
	}

	close(parentModel.release)
	parentOutcome, err := parentHandle.Wait(context.Background())
	if err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
	if parentOutcome.Status != TurnCompleted {
		t.Fatalf("parent status = %q, want %q", parentOutcome.Status, TurnCompleted)
	}
}

// TestNewSubagentToolRequiresDescription 验证子 Agent 工具必须带描述：
// 生命周期约定就在描述里，不能依赖写在 Runtime 里的默认文案。
func TestNewSubagentToolRequiresDescription(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	if _, err := NewSubagentTool(manager, SubagentToolConfig{
		AgentType: domain.AgentTypeSub,
	}); err == nil {
		t.Fatal("NewSubagentTool() without description error = nil, want an error")
	}
	if _, err := NewSubagentTool(manager, SubagentToolConfig{
		AgentType:   domain.AgentTypeSub,
		Description: "   ",
	}); err == nil {
		t.Fatal("NewSubagentTool() with blank description error = nil, want an error")
	}
}

// TestSubagentToolReturnsChildIDFromCallerContext 验证子 Agent 工具立即返回子轮次标识。
func TestSubagentToolReturnsChildIDFromCallerContext(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	parent := newRuntimeTestAgent(t, fakeLLM{})
	child := newRuntimeTestAgent(t, fakeLLM{})
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: child,
	}); err != nil {
		t.Fatalf("RegisterAgent(child) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: parent,
	}); err != nil {
		t.Fatalf("RegisterAgent(parent) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent-session", domain.AgentTypeMain)
	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent-session",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	if _, err := parentHandle.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}

	tool, err := NewSubagentTool(manager, SubagentToolConfig{
		AgentType:   domain.AgentTypeSub,
		Description: "delegate a task to a child agent",
	})
	if err != nil {
		t.Fatalf("NewSubagentTool() error = %v", err)
	}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		json.RawMessage(`{"prompt":"child task"}`),
	)
	if result.IsError {
		t.Fatalf("SubagentTool.Execute() error = %s", result.Content)
	}
	var output struct {
		// ChildTurnID 是子 Agent 工具返回的子轮次标识。
		ChildTurnID string `json:"child_turn_id"`
	}
	if err := json.Unmarshal([]byte(result.Content), &output); err != nil {
		t.Fatalf("decode subagent result: %v", err)
	}
	if output.ChildTurnID == "" {
		t.Fatal("child_turn_id is empty")
	}

	manager.mu.RLock()
	childHandle := manager.turnHandles[output.ChildTurnID]
	manager.mu.RUnlock()
	if childHandle == nil {
		t.Fatalf("child turn %q is not registered", output.ChildTurnID)
	}
	if childHandle.Info().ParentTurnID != parentHandle.Info().TurnID {
		t.Fatalf("child parent = %q, want %q", childHandle.Info().ParentTurnID, parentHandle.Info().TurnID)
	}
	if _, err := childHandle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}
}

// TestManagerInterjectQueuesNextStepMessage 验证下一步注入进入当前轮次收件箱。
func TestManagerInterjectQueuesNextStepMessage(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "finished",
	}
	testAgent := newRuntimeTestAgent(t, model)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-1", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-1",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("start")},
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

	if err := manager.Interject(context.Background(), InterjectRequest{
		TurnID: handle.Info().TurnID,
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("steer")},
		},
	}); err != nil {
		t.Fatalf("Interject() error = %v", err)
	}
	if !handle.inbox.HasNextStep() {
		t.Fatal("interjection was not queued for the next step")
	}

	close(model.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
}

// TestManagerInterjectNextTurnStartsFollowup 验证下一轮注入在当前轮次后启动后续轮次。
func TestManagerInterjectNextTurnStartsFollowup(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "followup done",
	}
	testAgent := newRuntimeTestAgent(t, model)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-1", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-1",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("start")},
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

	if err := manager.Interject(context.Background(), InterjectRequest{
		TurnID: handle.Info().TurnID,
		Target: domain.InboxNextTurn,
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("continue later")},
		},
	}); err != nil {
		t.Fatalf("Interject() error = %v", err)
	}

	close(model.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	deadline := time.After(2 * time.Second)
	for {
		count, err := manager.TurnCount(context.Background(), "session-1")
		if err != nil {
			t.Fatalf("TurnCount() error = %v", err)
		}
		if count >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("TurnCount() = %d, want followup turn", count)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// TestFollowupTurnIncludesSessionHistory 验证后续轮次携带已有会话历史。
func TestFollowupTurnIncludesSessionHistory(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	model := &historyLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	testAgent := newRuntimeTestAgent(t, model)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-history", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-history",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("start")},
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

	if err := manager.Interject(context.Background(), InterjectRequest{
		TurnID: handle.Info().TurnID,
		Target: domain.InboxNextTurn,
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("continue")},
		},
	}); err != nil {
		t.Fatalf("Interject() error = %v", err)
	}
	close(model.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	var request domain.LLMRequest
	deadline := time.After(2 * time.Second)
	for {
		if recorded, ok := model.requestAt(1); ok {
			request = recorded
			break
		}
		select {
		case <-deadline:
			t.Fatal("followup model request was not recorded")
		case <-time.After(5 * time.Millisecond):
		}
	}

	var texts []string
	for _, message := range request.Messages {
		texts = append(texts, messageText(message))
	}
	want := []string{"start", "history answer 1", "continue"}
	if len(texts) != len(want) {
		t.Fatalf("followup history = %#v, want %#v", texts, want)
	}
	for index := range want {
		if texts[index] != want[index] {
			t.Fatalf("followup history = %#v, want %#v", texts, want)
		}
	}
}

// TestSendMessageQueuesToRunningChild 验证父 Agent 可向运行中的子轮次发送消息。
func TestSendMessageQueuesToRunningChild(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	parent := newRuntimeTestAgent(t, fakeLLM{})
	childModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "child done",
	}
	child := newRuntimeTestAgent(t, childModel)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: child,
	}); err != nil {
		t.Fatalf("RegisterAgent(child) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: parent,
	}); err != nil {
		t.Fatalf("RegisterAgent(parent) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent-session", domain.AgentTypeMain)

	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent-session",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	if _, err := parentHandle.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}

	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	select {
	case <-childModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("child model did not start")
	}

	if err := manager.SendMessage(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		childHandle.Info().TurnID,
		"steer child",
	); err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
	if !childHandle.inbox.HasNextStep() {
		t.Fatal("send_message did not queue to child next-step")
	}

	close(childModel.release)
	if _, err := childHandle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}
}

// TestSendMessageRejectsUnknownTurn 验证目标轮次不存在时直接报错。
func TestSendMessageRejectsUnknownTurn(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	err := manager.SendMessage(
		context.Background(),
		domain.ToolExecutionContext{TurnID: "sender-turn"},
		"missing-turn",
		"hello",
	)
	if !errors.Is(err, apperrors.ErrRuntimeTurnNotFound) {
		t.Fatalf(
			"SendMessage() error = %v, want ErrRuntimeTurnNotFound",
			err,
		)
	}
}

// blockingLLM 是阻塞到测试放行后返回文本的模型。
type blockingLLM struct {
	// started 在模型开始生成时关闭。
	started chan struct{}
	// release 用于控制模型何时继续。
	release chan struct{}
	// answer 是模型返回的文本。
	answer string
	// once 保证 started 只关闭一次。
	once sync.Once
}

// Generate 通知开始并等待放行或上下文取消。
func (l *blockingLLM) Generate(
	ctx context.Context,
	_ domain.LLMRequest,
) (domain.LLMResponse, error) {
	l.once.Do(func() { close(l.started) })
	select {
	case <-l.release:
		return textResponse(l.answer), nil
	case <-ctx.Done():
		return domain.LLMResponse{}, ctx.Err()
	}
}

// Stream 返回错误，测试只走非流式路径。
func (l *blockingLLM) Stream(
	context.Context,
	domain.LLMRequest,
	domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, errors.New("stream should not be called")
}

// historyLLM 记录请求顺序并阻塞第一次生成的测试模型。
type historyLLM struct {
	// mu 保护请求记录。
	mu sync.Mutex
	// requests 保存收到的请求。
	requests []domain.LLMRequest
	// started 在第一次请求时关闭。
	started chan struct{}
	// release 用于放行第一次请求。
	release chan struct{}
}

// Generate 记录请求，首次调用等待放行，后续调用直接返回文本。
func (l *historyLLM) Generate(
	ctx context.Context,
	request domain.LLMRequest,
) (domain.LLMResponse, error) {
	l.mu.Lock()
	call := len(l.requests) + 1
	l.requests = append(l.requests, domain.LLMRequest{
		Model:              request.Model,
		InitialInstruction: request.InitialInstruction,
		Messages:           cloneRuntimeMessages(request.Messages),
		Tools:              request.Tools,
		MaxTokens:          request.MaxTokens,
	})
	l.mu.Unlock()

	if call == 1 {
		close(l.started)
		select {
		case <-l.release:
		case <-ctx.Done():
			return domain.LLMResponse{}, ctx.Err()
		}
	}
	return textResponse(fmt.Sprintf("history answer %d", call)), nil
}

// Stream 返回错误，测试只走非流式路径。
func (l *historyLLM) Stream(
	context.Context,
	domain.LLMRequest,
	domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, errors.New("stream should not be called")
}

// requestAt 返回指定下标的已记录请求。
func (l *historyLLM) requestAt(index int) (domain.LLMRequest, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if index < 0 || index >= len(l.requests) {
		return domain.LLMRequest{}, false
	}
	return l.requests[index], true
}

// newRuntimeTestAgent 创建指定模型的测试 Agent。
func newRuntimeTestAgent(t *testing.T, model domain.LLM) *agent.ReActAgent {
	t.Helper()
	testAgent, err := agent.NewReActAgent(agent.ReActConfig{
		Model:          model,
		ContextManager: newRuntimeContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	return testAgent
}

// textResponse 构造只包含文本的助手响应。
func textResponse(text string) domain.LLMResponse {
	return domain.LLMResponse{
		Message: domain.Message{
			ID:   "assistant-" + text,
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: text},
			},
		},
		StopReason: domain.LLMStopReasonEndTurn,
	}
}

// TestSubagentSessionTitle 验证子会话标题带 sub_ 前缀、折叠为单行并截断超长提示。
func TestSubagentSessionTitle(t *testing.T) {
	tests := []struct {
		// name 是子测试名称。
		name string
		// prompt 是子任务提示。
		prompt string
		// prefix 是期望的标题前缀。
		prefix string
		// exact 表示是否要求与期望值完全一致。
		exact bool
		// want 是期望的完整标题。
		want string
	}{
		{
			name:   "plain prompt",
			prompt: "read the login handler",
			exact:  true,
			want:   "sub_read the login handler",
		},
		{
			name:   "multiline prompt folds",
			prompt: "read login\n\n  and summarize ",
			exact:  true,
			want:   "sub_read login and summarize",
		},
		{
			name:   "blank prompt falls back",
			prompt: "  \n\t ",
			exact:  true,
			want:   "subagent",
		},
		{
			name:   "long prompt truncates",
			prompt: strings.Repeat("长任务", 30),
			prefix: "sub_长任务",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := subagentSessionTitle(test.prompt)
			if test.exact {
				if got != test.want {
					t.Fatalf("subagentSessionTitle(%q) = %q, want %q", test.prompt, got, test.want)
				}
				return
			}
			if !strings.HasPrefix(got, test.prefix) {
				t.Fatalf("title = %q, want prefix %q", got, test.prefix)
			}
			if !strings.HasSuffix(got, "…") {
				t.Fatalf("title = %q, want ellipsis suffix", got)
			}
			if runes := []rune(got); len(runes) > 41 {
				t.Fatalf("title runes = %d, want at most 41", len(runes))
			}
		})
	}
}

// TestSessionTreeIncludesMainAndChild 验证两层架构下从子会话能回到主会话。
func TestSessionTreeIncludesMainAndChild(t *testing.T) {
	t.Parallel()

	now := time.Now()
	repository := &fakeSessionRepository{sessions: map[string]domain.Session{
		"main": {
			ID:        "main",
			Title:     "main task",
			AgentType: domain.AgentTypeMain,
			CreatedAt: now,
		},
		"child-a": {
			ID:              "child-a",
			Title:           "sub_a",
			AgentType:       domain.AgentTypeSub,
			ParentSessionID: "main",
			CreatedAt:       now.Add(time.Second),
		},
		"closed": {
			ID:              "closed",
			Title:           "sub_closed",
			AgentType:       domain.AgentTypeSub,
			ParentSessionID: "main",
			ClosedAt:        now,
			CreatedAt:       now.Add(3 * time.Second),
		},
		"other": {
			ID:        "other",
			Title:     "other",
			AgentType: domain.AgentTypeMain,
			CreatedAt: now,
		},
	}}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)

	entries, err := manager.SessionTree(context.Background(), "child-a")
	if err != nil {
		t.Fatalf("SessionTree() error = %v", err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Session.ID)
	}
	want := []string{"main", "child-a"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("SessionTree() = %v, want %v", got, want)
	}
}

// TestSessionTreeReportsRunningChild 验证列表能区分运行中的子代理。
func TestSessionTreeReportsRunningChild(t *testing.T) {
	t.Parallel()

	repository := &fakeSessionRepository{}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "child done",
	}
	child := newRuntimeTestAgent(t, model)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: child,
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "main", domain.AgentTypeMain)
	if _, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:              "child",
		ParentSessionID: "main",
		AgentType:       domain.AgentTypeSub,
	}); err != nil {
		t.Fatalf("CreateSession(child) error = %v", err)
	}

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "child",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("child task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(child) error = %v", err)
	}
	select {
	case <-model.started:
	case <-time.After(2 * time.Second):
		t.Fatal("child model did not start")
	}

	entries, err := manager.SessionTree(context.Background(), "main")
	if err != nil {
		t.Fatalf("SessionTree() error = %v", err)
	}
	if len(entries) < 2 || entries[1].Session.ID != "child" {
		t.Fatalf("SessionTree() = %#v, want main and child", entries)
	}
	if entries[1].Status != TurnRunning {
		t.Fatalf("child status = %q, want %q", entries[1].Status, TurnRunning)
	}

	close(model.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}
}

// TestSendMessageAllowsLaterParentTurn 验证主会话后续轮次仍能管理之前启动的子代理。
func TestSendMessageAllowsLaterParentTurn(t *testing.T) {
	t.Parallel()

	repository := &fakeSessionRepository{}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)

	first, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("first")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(first) error = %v", err)
	}
	if _, err := first.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait() error = %v", err)
	}
	child, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: first.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	if _, err := child.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}

	second, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("second")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(second) error = %v", err)
	}
	if _, err := second.Wait(context.Background()); err != nil {
		t.Fatalf("second Wait() error = %v", err)
	}

	err = manager.SendMessage(
		context.Background(),
		domain.ToolExecutionContext{
			TurnID:    second.Info().TurnID,
			SessionID: "parent",
		},
		child.Info().TurnID,
		"continue",
	)
	if err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
}

// TestSendMessageToParentQueuesMessageToRunningParent 验证子代理可以通过统一
// 入口向运行中的父代理多次发送消息。
func TestSendMessageToParentQueuesMessageToRunningParent(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	parentModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "parent done",
	}
	childModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "child done",
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, parentModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: newRuntimeTestAgent(t, childModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)
	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	select {
	case <-parentModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("parent model did not start")
	}
	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	select {
	case <-childModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("child model did not start")
	}

	for _, text := range []string{"progress one", "question two"} {
		err = manager.SendMessageTo(
			context.Background(),
			domain.ToolExecutionContext{TurnID: childHandle.Info().TurnID},
			"parent",
			text,
		)
		if err != nil {
			t.Fatalf("SendMessageTo() error = %v", err)
		}
	}
	if !parentHandle.inbox.HasNextStep() {
		t.Fatal("SendMessageTo() did not queue to the parent")
	}
	messages := parentHandle.inbox.DrainNextStep()
	if len(messages) != 2 {
		t.Fatalf("parent inbox messages = %d, want 2", len(messages))
	}
	if messages[0].Source.Kind != domain.MessageSourceSubagent {
		t.Fatalf(
			"message source = %q, want %q",
			messages[0].Source.Kind,
			domain.MessageSourceSubagent,
		)
	}

	close(childModel.release)
	if _, err := childHandle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}
	close(parentModel.release)
	if _, err := parentHandle.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
}

// TestCloseSubagentCancelsChildAndHidesFromTree 验证 force 关闭子代理会取消运行中的
// 轮次、从列表移除并拒绝后续消息。
func TestCloseSubagentCancelsChildAndHidesFromTree(t *testing.T) {
	t.Parallel()

	repository := &fakeSessionRepository{}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	parentModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "parent done",
	}
	childModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "child done",
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, parentModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: newRuntimeTestAgent(t, childModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)
	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	select {
	case <-parentModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("parent model did not start")
	}
	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	select {
	case <-childModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("child model did not start")
	}

	results, err := manager.CloseSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID, SessionID: "parent"},
		childHandle.Info().TurnID,
		true,
	)
	if err != nil {
		t.Fatalf("CloseSubagent() error = %v", err)
	}
	if len(results) != 1 || !results[0].Closed {
		t.Fatalf("CloseSubagent() results = %#v, want one closed child", results)
	}
	outcome, err := childHandle.Wait(context.Background())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("child Wait() error = %v, want context.Canceled", err)
	}
	if outcome.Status != TurnCanceled {
		t.Fatalf("child status = %q, want %q", outcome.Status, TurnCanceled)
	}

	entries, err := manager.SessionTree(context.Background(), "parent")
	if err != nil {
		t.Fatalf("SessionTree() error = %v", err)
	}
	if len(entries) != 1 || entries[0].Session.ID != "parent" {
		t.Fatalf("SessionTree() = %#v, want only parent", entries)
	}

	err = manager.SendMessage(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID, SessionID: "parent"},
		childHandle.Info().TurnID,
		"still there?",
	)
	if !errors.Is(err, apperrors.ErrRuntimeSubagentClosed) {
		t.Fatalf("SendMessage() error = %v, want ErrRuntimeSubagentClosed", err)
	}

	// 子轮次已经结束，释放父模型以便测试收尾。
	close(parentModel.release)
	if _, err := parentHandle.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
}

// TestSendMessageToolRoutesBothDirections 验证父子 Agent 共用一个工具：带子轮次
// 标识时发给子代理，省略时发给父 Agent。
func TestSendMessageToolRoutesBothDirections(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	parentModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "parent done",
	}
	childModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "child done",
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, parentModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: newRuntimeTestAgent(t, childModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)
	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	select {
	case <-parentModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("parent model did not start")
	}
	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	select {
	case <-childModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("child model did not start")
	}

	tool := NewSendMessageTool(manager)
	toChild := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{
			TurnID:    parentHandle.Info().TurnID,
			SessionID: "parent",
		},
		json.RawMessage(fmt.Sprintf(
			`{"target":%q,"message":"hurry up"}`,
			childHandle.Info().TurnID,
		)),
	)
	if toChild.IsError {
		t.Fatalf("send_message(child) error = %s", toChild.Content)
	}
	if !childHandle.inbox.HasNextStep() {
		t.Fatal("send_message(child) did not queue to the child")
	}
	childHandle.inbox.DrainNextStep()

	toParent := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{TurnID: childHandle.Info().TurnID},
		json.RawMessage(`{"target":"parent","message":"progress"}`),
	)
	if toParent.IsError {
		t.Fatalf("send_message(parent) error = %s", toParent.Content)
	}
	if !parentHandle.inbox.HasNextStep() {
		t.Fatal("send_message(parent) did not queue to the parent")
	}
	messages := parentHandle.inbox.DrainNextStep()
	if len(messages) != 1 ||
		messages[0].Source.Kind != domain.MessageSourceSubagent {
		t.Fatalf("parent inbox = %#v, want one subagent message", messages)
	}

	close(childModel.release)
	if _, err := childHandle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}
	close(parentModel.release)
	if _, err := parentHandle.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
}

// TestSubagentCannotStartNestedSubagent 验证当前 main/sub 两层架构下，子 Agent
// 不能再创建子 Agent。
func TestSubagentCannotStartNestedSubagent(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)

	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	if _, err := parentHandle.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	if _, err := childHandle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}

	_, err = manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: childHandle.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"nested task",
	)
	if !errors.Is(err, apperrors.ErrRuntimeSubagentDepth) {
		t.Fatalf("nested StartSubagent() error = %v, want ErrRuntimeSubagentDepth", err)
	}
}

// newSubagentPersistenceStores 创建测试用的会话与消息仓储。
func newSubagentPersistenceStores(
	t *testing.T,
) (domain.SessionRepository, domain.MessageRepository) {
	t.Helper()
	db := openRuntimePersistenceDB(t)
	return repository.NewSessionStore(db, time.UTC),
		repository.NewMessageStore(db, time.UTC)
}

// countingLLM 返回带递增标识的固定文本响应。
//
// 持久化测试里多条助手消息共用固定 ID 会违反主键约束，因此每次生成都
// 分配一个新的消息标识。
type countingLLM struct{}

// Generate 返回一条只含文本的助手响应。
func (l *countingLLM) Generate(
	context.Context,
	domain.LLMRequest,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{
		Message: domain.Message{
			ID:   nextRuntimeID("assistant"),
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: "done"},
			},
		},
		StopReason: domain.LLMStopReasonEndTurn,
	}, nil
}

// Stream 返回错误，测试只走非流式路径。
func (l *countingLLM) Stream(
	context.Context,
	domain.LLMRequest,
	domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, errors.New("stream should not be called")
}

// newRegisteredSubagentManager 创建注册了 main/sub 两类 Agent 的 Runtime。
func newRegisteredSubagentManager(
	t *testing.T,
	sessions domain.SessionRepository,
	messages domain.MessageRepository,
) *Manager {
	t.Helper()
	manager := NewManagerWithRepositories(sessions, messages, nil, nil, nil, nil)
	model := &countingLLM{}
	for _, agentType := range []domain.AgentType{
		domain.AgentTypeMain,
		domain.AgentTypeSub,
	} {
		worker, err := agent.NewReActAgent(agent.ReActConfig{
			Model:             model,
			ContextManager:    newRuntimeContextManager(t),
			MessageRepository: messages,
		})
		if err != nil {
			t.Fatalf("NewReActAgent() error = %v", err)
		}
		if err := manager.RegisterAgent(AgentRegistration{
			Type:  agentType,
			Agent: worker,
		}); err != nil {
			t.Fatalf("RegisterAgent(%s) error = %v", agentType, err)
		}
	}
	return manager
}

// runSubagentTestTurn 在指定会话启动一个轮次并等待其完成，返回轮次标识。
func runSubagentTestTurn(
	t *testing.T,
	manager *Manager,
	sessionID string,
	messageID string,
	text string,
) string {
	t.Helper()
	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: sessionID,
		Input: domain.TurnInput{
			Messages: []domain.Message{{
				ID:    messageID,
				Role:  domain.RoleUser,
				Parts: []domain.ContentPart{domain.TextPart{Text: text}},
			}},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(%s) error = %v", sessionID, err)
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait(%s) error = %v", sessionID, err)
	}
	return handle.Info().TurnID
}

// createSubagentTestSessions 创建一对父子会话并在子会话写入来源记录。
//
// 来源记录模拟 StartSubagent 落库的首条输入消息，使进程重启后仍能还原
// 派生该子会话的父轮次。
func createSubagentTestSessions(
	t *testing.T,
	manager *Manager,
	messages domain.MessageRepository,
) (string, string) {
	t.Helper()
	createRuntimeTestSession(t, manager, "detached-parent", domain.AgentTypeMain)
	if _, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:              "detached-child",
		ParentSessionID: "detached-parent",
		AgentType:       domain.AgentTypeSub,
	}); err != nil {
		t.Fatalf("CreateSession(child) error = %v", err)
	}
	parentTurnID := runSubagentTestTurn(
		t,
		manager,
		"detached-parent",
		"detached-parent-input",
		"parent task",
	)
	if _, err := messages.Append(context.Background(), []domain.Message{{
		ID:        "subagent-seed",
		SessionID: "detached-child",
		Role:      domain.RoleUser,
		Source: domain.MessageSource{
			Kind:         domain.MessageSourceAgent,
			ParentTurnID: parentTurnID,
		},
		Parts:     []domain.ContentPart{domain.TextPart{Text: "child task"}},
		CreatedAt: time.Now(),
	}}); err != nil {
		t.Fatalf("Append(seed) error = %v", err)
	}
	return parentTurnID, "detached-child"
}

// findDeliveredMessage 在会话消息里查找包含指定文本的一条消息。
//
// 投递会异步启动后续轮次，会话尾部随时可能追加新的助手消息，因此不能
// 直接取最后一条。
func findDeliveredMessage(
	t *testing.T,
	messages domain.MessageRepository,
	sessionID string,
	text string,
) domain.Message {
	t.Helper()
	stored, err := messages.List(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("List(%s) error = %v", sessionID, err)
	}
	for _, message := range stored {
		if strings.Contains(messageText(message), text) {
			return message
		}
	}
	t.Fatalf("session %s has no message containing %q", sessionID, text)
	return domain.Message{}
}

// TestSendMessageToParentFromDetachedTurn 验证子会话中由用户直接启动的轮次
// 即使没有父轮次标识，仍能把消息投递给父会话。
//
// 对应在 TUI 的 /subagent 里切进子会话手动发消息：这类轮次不经过
// StartSubagent，TurnInfo.ParentTurnID 为空。
func TestSendMessageToParentFromDetachedTurn(t *testing.T) {
	sessions, messages := newSubagentPersistenceStores(t)
	manager := newRegisteredSubagentManager(t, sessions, messages)
	parentTurnID, childSessionID := createSubagentTestSessions(t, manager, messages)
	childTurnID := runSubagentTestTurn(
		t,
		manager,
		childSessionID,
		"detached-child-input",
		"continue",
	)

	if err := manager.SendMessageTo(
		context.Background(),
		domain.ToolExecutionContext{
			TurnID:    childTurnID,
			SessionID: childSessionID,
		},
		"parent",
		"调研报告已写入 docs/egolite.md",
	); err != nil {
		t.Fatalf("SendMessageTo(parent) error = %v", err)
	}

	delivered := findDeliveredMessage(
		t,
		messages,
		"detached-parent",
		"egolite.md",
	)
	if delivered.Source.Kind != domain.MessageSourceSubagent {
		t.Fatalf(
			"delivered source = %q, want %q",
			delivered.Source.Kind,
			domain.MessageSourceSubagent,
		)
	}
	if delivered.Source.ChildTurnID != childTurnID {
		t.Fatalf(
			"delivered child turn = %q, want %q",
			delivered.Source.ChildTurnID,
			childTurnID,
		)
	}
	if delivered.Source.ParentTurnID != parentTurnID {
		t.Fatalf(
			"delivered parent turn = %q, want %q",
			delivered.Source.ParentTurnID,
			parentTurnID,
		)
	}
}

// TestSendMessageToParentAfterRestart 验证进程重启后父子关系只存在于仓储时，
// 子会话仍能把消息投递给父会话，并从历史消息恢复父轮次标识。
func TestSendMessageToParentAfterRestart(t *testing.T) {
	sessions, messages := newSubagentPersistenceStores(t)
	first := newRegisteredSubagentManager(t, sessions, messages)
	parentTurnID, childSessionID := createSubagentTestSessions(t, first, messages)

	// 用同一组仓储重建 Runtime，等价于重启进程：turnHandles 为空。
	restarted := newRegisteredSubagentManager(t, sessions, messages)
	childTurnID := runSubagentTestTurn(
		t,
		restarted,
		childSessionID,
		"restarted-child-input",
		"continue",
	)
	if err := restarted.SendMessageTo(
		context.Background(),
		domain.ToolExecutionContext{
			TurnID:    childTurnID,
			SessionID: childSessionID,
		},
		"parent",
		"调研报告已写入 docs/egolite.md",
	); err != nil {
		t.Fatalf("SendMessageTo(parent) error = %v", err)
	}

	delivered := findDeliveredMessage(
		t,
		messages,
		"detached-parent",
		"egolite.md",
	)
	if delivered.Source.Kind != domain.MessageSourceSubagent {
		t.Fatalf(
			"delivered source = %q, want %q",
			delivered.Source.Kind,
			domain.MessageSourceSubagent,
		)
	}
	if delivered.Source.ParentTurnID != parentTurnID {
		t.Fatalf(
			"recovered parent turn = %q, want %q",
			delivered.Source.ParentTurnID,
			parentTurnID,
		)
	}
}

// waitTurnStarted 等待订阅者收到的下一个轮次开始事件。
func waitTurnStarted(t *testing.T, subscription *SessionSubscription) domain.TurnEvent {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case event, ok := <-subscription.Events():
			if !ok {
				t.Fatalf("subscription closed: %v", subscription.Err())
			}
			if event.Event.Type == domain.EventTurnStarted {
				return event.Event
			}
		case <-timeout:
			t.Fatal("did not receive a turn started event")
		}
	}
}

// TestTurnStartedCarriesAgentInputOnFollowupTurn 验证子 Agent 向已经结束的父轮次
// 投递消息时，Runtime 另起的后续轮次把这条输入带在轮次开始事件里，订阅者因此
// 不需要等下一次从仓储重建 transcript 才能显示它。
func TestTurnStartedCarriesAgentInputOnFollowupTurn(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)

	parent, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	if _, err := parent.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
	child, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parent.Info().TurnID},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	if _, err := child.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	subscription, err := manager.SubscribeSession(ctx, "parent")
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}
	defer subscription.Close()

	// 父轮次已经结束，这次投递会让 Runtime 在同一会话里另起一轮。
	if err := manager.SendMessage(
		context.Background(),
		domain.ToolExecutionContext{
			TurnID:    child.Info().TurnID,
			SessionID: child.Info().SessionID,
		},
		parent.Info().TurnID,
		"child report",
	); err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}

	started := waitTurnStarted(t, subscription)
	if len(started.NewMessages) != 1 {
		t.Fatalf("turn started inputs = %d, want 1", len(started.NewMessages))
	}
	if got := messageText(started.NewMessages[0]); got != "child report" {
		t.Fatalf("turn started input text = %q, want child report", got)
	}
	if got := started.NewMessages[0].Source.Kind; got != domain.MessageSourceSubagent {
		t.Fatalf(
			"turn started input source = %q, want %q",
			got,
			domain.MessageSourceSubagent,
		)
	}
}

// TestTurnStartedCarriesLeftoverInput 验证轮次结束时收件箱余量被升级成后续轮次
// 时，这些输入同样出现在轮次开始事件里。
//
// 事件按原样携带本轮新增输入，用户排队的输入也在其中，由前端按来源自行挑选：
// 前端自己提交过的就不再建块。
func TestTurnStartedCarriesLeftoverInput(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)

	first, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("first task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(first) error = %v", err)
	}
	if _, err := first.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	subscription, err := manager.SubscribeSession(ctx, "parent")
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}
	defer subscription.Close()

	late := domain.Message{
		ID:   "agent-message",
		Role: domain.RoleUser,
		Source: domain.MessageSource{
			Kind:         domain.MessageSourceSubagent,
			ParentTurnID: first.Info().TurnID,
			ChildTurnID:  "turn-child",
		},
		Parts:     []domain.ContentPart{domain.TextPart{Text: "late report"}},
		CreatedAt: time.Now(),
	}
	queuedUser := userMessage("queued input")
	queuedUser.Source = domain.MessageSource{Kind: domain.MessageSourceUser}

	if err := manager.startFollowupWithMessages(
		first,
		[]domain.Message{late, queuedUser},
	); err != nil {
		t.Fatalf("startFollowupWithMessages() error = %v", err)
	}

	started := waitTurnStarted(t, subscription)
	if len(started.NewMessages) != 2 {
		t.Fatalf("turn started inputs = %d, want 2", len(started.NewMessages))
	}
	if got := messageText(started.NewMessages[0]); got != "late report" {
		t.Fatalf("first turn started input = %q, want late report", got)
	}
	if got := started.NewMessages[0].Source.Kind; got != domain.MessageSourceSubagent {
		t.Fatalf("first input source = %q, want %q", got, domain.MessageSourceSubagent)
	}
	if got := messageText(started.NewMessages[1]); got != "queued input" {
		t.Fatalf("second turn started input = %q, want the queued user input", got)
	}
}
