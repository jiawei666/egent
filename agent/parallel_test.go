package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
)

// TestReActAgentRunsParallelSafeToolsConcurrently 验证并发安全工具确实并行执行。
func TestReActAgentRunsParallelSafeToolsConcurrently(t *testing.T) {
	t.Parallel()

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })

	tool := &parallelProbeTool{started: started, release: release}
	tools, err := domain.NewToolRegistry(tool)
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}

	var calls atomic.Int32
	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			if calls.Add(1) == 1 {
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "assistant-tools",
						Role: domain.RoleAssistant,
						Parts: []domain.ContentPart{
							domain.ToolCallPart{
								CallID:    "call-1",
								Name:      "probe",
								Arguments: json.RawMessage(`{"value":"one"}`),
							},
							domain.ToolCallPart{
								CallID:    "call-2",
								Name:      "probe",
								Arguments: json.RawMessage(`{"value":"two"}`),
							},
						},
					},
					StopReason: domain.LLMStopReasonToolCalls,
				}, nil
			}
			return textResponse("parallel done"), nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:                 "worker",
		Model:                model,
		Tools:                tools,
		ContextManager:       newTestContextManager(t),
		MaxParallelToolCalls: 2,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-parallel",
		Messages: []domain.Message{userMessage("run both")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}

	timeout := time.After(2 * time.Second)
	for index := 0; index < 2; index++ {
		select {
		case <-started:
		case <-timeout:
			t.Fatal("parallel tools did not start together")
		}
	}
	releaseOnce.Do(func() { close(release) })

	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if got := messageText(result.Message); got != "parallel done" {
		t.Fatalf("result text = %q, want %q", got, "parallel done")
	}
}

// TestReActAgentConsumesNextStepInboxMessages 验证下一步收件箱消息会在步骤边界进入请求。
func TestReActAgentConsumesNextStepInboxMessages(t *testing.T) {
	t.Parallel()

	inbox := domain.NewMessageInbox()
	tools, err := domain.NewToolRegistry(&injectMessageTool{inbox: inbox})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}

	var (
		calls           atomic.Int32
		sawInterjection atomic.Bool
	)
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			if calls.Add(1) == 1 {
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "assistant-tool",
						Role: domain.RoleAssistant,
						Parts: []domain.ContentPart{
							domain.ToolCallPart{
								CallID:    "call-1",
								Name:      "inject",
								Arguments: json.RawMessage(`{}`),
							},
						},
					},
					StopReason: domain.LLMStopReasonToolCalls,
				}, nil
			}
			for _, message := range request.Messages {
				if strings.Contains(messageText(message), "steering message") {
					sawInterjection.Store(true)
				}
			}
			return textResponse("steering consumed"), nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:           "worker",
		Model:          model,
		Tools:          tools,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-inbox",
		Messages: []domain.Message{userMessage("start")},
		Inbox:    inbox,
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if !sawInterjection.Load() {
		t.Fatal("next-step message was not included in the following model request")
	}
}

// parallelProbeTool 是通过通道协调并发执行的测试工具。
type parallelProbeTool struct {
	// started 在工具开始执行时发送通知。
	started chan<- struct{}
	// release 用于控制工具何时结束。
	release <-chan struct{}
}

// Definition 返回并发探测工具的模型定义。
func (t *parallelProbeTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "probe",
		Description: "Test parallel scheduling.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}
}

// IsConcurrencySafe 报告并发探测工具可并发调用。
func (t *parallelProbeTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// Execute 通知开始并等待测试放行。
func (t *parallelProbeTool) Execute(
	ctx context.Context,
	_ domain.ToolExecutionContext,
	_ json.RawMessage,
) domain.ToolResult {
	select {
	case t.started <- struct{}{}:
	case <-ctx.Done():
		return domain.ToolResult{Content: ctx.Err().Error(), IsError: true}
	}
	select {
	case <-t.release:
		return domain.ToolResult{Content: "ok"}
	case <-ctx.Done():
		return domain.ToolResult{Content: ctx.Err().Error(), IsError: true}
	case <-time.After(2 * time.Second):
		return domain.ToolResult{Content: "parallel wait timed out", IsError: true}
	}
}

// injectMessageTool 在执行时向收件箱注入测试消息。
type injectMessageTool struct {
	// inbox 是接收注入消息的轮次收件箱。
	inbox *domain.MessageInbox
}

// Definition 返回收件箱注入工具的模型定义。
func (t *injectMessageTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "inject",
		Description: "Inject one message into the current turn inbox.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}
}

// Execute 向收件箱投递一条下一步消息。
func (t *injectMessageTool) Execute(
	_ context.Context,
	_ domain.ToolExecutionContext,
	_ json.RawMessage,
) domain.ToolResult {
	t.inbox.Push(domain.InboxNextStep, domain.Message{
		ID:   "injected-1",
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "steering message"},
		},
	})
	return domain.ToolResult{Content: "injected"}
}

// IsConcurrencySafe 报告收件箱注入工具必须独占执行。
func (t *injectMessageTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return false
}

// TestReActAgentClassifiesEachToolCallByArguments 验证每个工具调用按自身参数分类。
func TestReActAgentClassifiesEachToolCallByArguments(t *testing.T) {
	t.Parallel()

	probe := &dynamicProbeTool{
		started:       make(chan string, 5),
		releaseFirst:  make(chan struct{}),
		releaseSecond: make(chan struct{}),
	}
	registry, err := domain.NewToolRegistry(probe)
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:                 "worker",
		Model:                &fakeLLM{},
		Tools:                registry,
		ContextManager:       newTestContextManager(t),
		MaxParallelToolCalls: 2,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	var (
		releaseFirstOnce  sync.Once
		releaseSecondOnce sync.Once
	)
	defer releaseFirstOnce.Do(func() { close(probe.releaseFirst) })
	defer releaseSecondOnce.Do(func() { close(probe.releaseSecond) })

	turnCtx, stream, writer := newEventStream(context.Background(), "turn-dynamic")
	defer stream.Close()

	calls := []domain.ToolCallPart{
		dynamicProbeCall("call-1", "read-1", "read"),
		dynamicProbeCall("call-2", "read-2", "read"),
		dynamicProbeCall("call-3", "write-1", "write"),
		dynamicProbeCall("call-4", "read-3", "read"),
		dynamicProbeCall("call-5", "read-4", "read"),
	}

	var results []executedToolCall
	executed := make(chan struct{})
	go func() {
		defer close(executed)
		results = reActAgent.executeToolCalls(
			turnCtx,
			calls,
			reActAgent.toolCall(&TurnContext{
				TurnID:    "turn-dynamic",
				SessionID: "session-dynamic",
				AgentName: "worker",
			}),
			writer,
			1,
		)
	}()

	firstGroup := receiveStartedLabels(t, probe.started, 2)
	if !sameLabelSet(firstGroup, []string{"read-1", "read-2"}) {
		t.Fatalf("first parallel group = %#v, want read-1 and read-2", firstGroup)
	}
	releaseFirstOnce.Do(func() { close(probe.releaseFirst) })

	if label := receiveStartedLabel(t, probe.started); label != "write-1" {
		t.Fatalf("exclusive call started as %q, want write-1", label)
	}

	secondGroup := receiveStartedLabels(t, probe.started, 2)
	if !sameLabelSet(secondGroup, []string{"read-3", "read-4"}) {
		t.Fatalf("second parallel group = %#v, want read-3 and read-4", secondGroup)
	}
	releaseSecondOnce.Do(func() { close(probe.releaseSecond) })

	select {
	case <-executed:
	case <-time.After(2 * time.Second):
		t.Fatal("tool calls did not finish")
	}

	for index, label := range []string{"read-1", "read-2", "write-1", "read-3", "read-4"} {
		if results[index].Result.Content != label {
			t.Fatalf("results[%d] = %q, want %q", index, results[index].Result.Content, label)
		}
	}
	maxActive, groups := probe.trace.snapshot()
	if maxActive != 2 {
		t.Fatalf("max concurrent tools = %d, want 2", maxActive)
	}
	if groups != 3 {
		t.Fatalf("execution groups = %d, want 3", groups)
	}
}

// TestReActAgentSerializesExclusiveToolCalls 验证独占工具不会并发执行。
func TestReActAgentSerializesExclusiveToolCalls(t *testing.T) {
	t.Parallel()

	probe := &dynamicProbeTool{
		started:       make(chan string, 2),
		releaseFirst:  make(chan struct{}),
		releaseSecond: make(chan struct{}),
	}
	registry, err := domain.NewToolRegistry(probe)
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:                 "worker",
		Model:                &fakeLLM{},
		Tools:                registry,
		ContextManager:       newTestContextManager(t),
		MaxParallelToolCalls: 2,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	turnCtx, stream, writer := newEventStream(context.Background(), "turn-exclusive")
	defer stream.Close()

	calls := []domain.ToolCallPart{
		dynamicProbeCall("call-1", "write-1", "write"),
		dynamicProbeCall("call-2", "write-2", "write"),
	}
	results := reActAgent.executeToolCalls(
		turnCtx,
		calls,
		reActAgent.toolCall(&TurnContext{
			TurnID:    "turn-exclusive",
			SessionID: "session-exclusive",
			AgentName: "worker",
		}),
		writer,
		1,
	)

	list := receiveStartedLabels(t, probe.started, 2)
	if !sameLabelSet(list, []string{"write-1", "write-2"}) {
		t.Fatalf("started labels = %#v", list)
	}
	for index, label := range []string{"write-1", "write-2"} {
		if results[index].Result.Content != label {
			t.Fatalf("results[%d] = %q, want %q", index, results[index].Result.Content, label)
		}
	}
	maxActive, groups := probe.trace.snapshot()
	if maxActive != 1 {
		t.Fatalf("max concurrent tools = %d, want 1", maxActive)
	}
	if groups != 2 {
		t.Fatalf("execution groups = %d, want 2", groups)
	}
}

// dynamicProbeTool 是按参数动态决定并发性的测试工具。
type dynamicProbeTool struct {
	// started 发送开始执行的调用标签。
	started chan string
	// releaseFirst 用于放行第一组并发调用。
	releaseFirst chan struct{}
	// releaseSecond 用于放行第二组并发调用。
	releaseSecond chan struct{}
	// trace 记录并发峰值和批次数量。
	trace concurrencyTrace
}

// Definition 返回动态探测工具的模型定义。
func (t *dynamicProbeTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "probe",
		Description: "Test argument-sensitive concurrency classification.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}
}

// IsConcurrencySafe 根据参数 mode 判断调用是否并发安全。
func (t *dynamicProbeTool) IsConcurrencySafe(arguments json.RawMessage) bool {
	var input struct {
		// Mode 是工具调用的并发模式。
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return false
	}
	return input.Mode == "read"
}

// Execute 根据参数模式等待对应批次放行并返回标签。
func (t *dynamicProbeTool) Execute(
	ctx context.Context,
	_ domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		// Label 是本次调用的测试标签。
		Label string `json:"label"`
		// Mode 是本次调用的并发模式。
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}

	t.trace.start()
	defer t.trace.end()
	select {
	case t.started <- input.Label:
	case <-ctx.Done():
		return domain.ToolResult{Content: ctx.Err().Error(), IsError: true}
	}

	if input.Mode == "read" {
		release := t.releaseFirst
		if input.Label == "read-3" || input.Label == "read-4" {
			release = t.releaseSecond
		}
		select {
		case <-release:
		case <-ctx.Done():
			return domain.ToolResult{Content: ctx.Err().Error(), IsError: true}
		case <-time.After(2 * time.Second):
			return domain.ToolResult{Content: "release timed out", IsError: true}
		}
	} else {
		time.Sleep(10 * time.Millisecond)
	}

	return domain.ToolResult{Content: input.Label}
}

// concurrencyTrace 记录工具并发执行峰值和批次数量。
type concurrencyTrace struct {
	// mu 保护并发统计。
	mu sync.Mutex
	// active 是当前正在执行的数量。
	active int
	// maxActive 是观测到的最大并发数。
	maxActive int
	// groups 是并发批次数量。
	groups int
}

// start 在调用开始时更新并发统计。
func (t *concurrencyTrace) start() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active == 0 {
		t.groups++
	}
	t.active++
	if t.active > t.maxActive {
		t.maxActive = t.active
	}
}

// end 在调用结束时递减活跃数量。
func (t *concurrencyTrace) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
}

// snapshot 返回并发峰值和批次数量快照。
func (t *concurrencyTrace) snapshot() (maxActive, groups int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.maxActive, t.groups
}

// dynamicProbeCall 构造带模式和标签的测试工具调用。
func dynamicProbeCall(callID, label, mode string) domain.ToolCallPart {
	return domain.ToolCallPart{
		CallID: callID,
		Name:   "probe",
		Arguments: json.RawMessage(fmt.Sprintf(
			`{"label":%q,"mode":%q}`,
			label,
			mode,
		)),
	}
}

// receiveStartedLabel 在超时前接收一个开始标签。
func receiveStartedLabel(t *testing.T, started <-chan string) string {
	t.Helper()
	select {
	case label := <-started:
		return label
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tool to start")
		return ""
	}
}

// receiveStartedLabels 在超时前接收指定数量的开始标签。
func receiveStartedLabels(t *testing.T, started <-chan string, count int) []string {
	t.Helper()
	labels := make([]string, 0, count)
	for len(labels) < count {
		labels = append(labels, receiveStartedLabel(t, started))
	}
	return labels
}

// sameLabelSet 忽略顺序比较两个标签集合是否相同。
func sameLabelSet(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	counts := make(map[string]int, len(want))
	for _, label := range want {
		counts[label]++
	}
	for _, label := range got {
		counts[label]--
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}
