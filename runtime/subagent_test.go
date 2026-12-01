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
)

// TestSubagentStartsChildAndDeliversResultToRunningParent 验证子 Agent 使用独立会话，
// 结果在父轮次运行期间进入下一步收件箱。
func TestSubagentStartsChildAndDeliversResultToRunningParent(t *testing.T) {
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

	deadline := time.After(2 * time.Second)
	for !parentHandle.inbox.HasNextStep() {
		select {
		case <-deadline:
			t.Fatal("subagent result was not queued to the parent")
		case <-time.After(5 * time.Millisecond):
		}
	}
	messages := parentHandle.inbox.DrainNextStep()
	if len(messages) != 1 {
		t.Fatalf("parent inbox messages = %d, want 1", len(messages))
	}
	if messages[0].Source.Kind != domain.MessageSourceSubagent {
		t.Fatalf("result source = %q, want %q", messages[0].Source.Kind, domain.MessageSourceSubagent)
	}
	if !strings.Contains(messageText(messages[0]), "done") {
		t.Fatalf("result text = %q, want child result", messageText(messages[0]))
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
		AgentType: domain.AgentTypeSub,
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

// TestSendMessageRejectsUnauthorizedCaller 验证非父轮次不能向子轮次发送消息。
func TestSendMessageRejectsUnauthorizedCaller(t *testing.T) {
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

	err = manager.SendMessage(
		context.Background(),
		domain.ToolExecutionContext{TurnID: "another-turn"},
		childHandle.Info().TurnID,
		"steer",
	)
	if !errors.Is(err, apperrors.ErrRuntimeSubagentUnauthorized) {
		t.Fatalf("SendMessage() error = %v, want ErrRuntimeSubagentUnauthorized", err)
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
