package observability

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
)

// TestTracingMiddlewareBuildsLangfuseHierarchy 验证 Agent、Step、模型和工具
// span 的父子关系及 Langfuse 关键属性。
func TestTracingMiddlewareBuildsLangfuseHierarchy(t *testing.T) {
	model := &traceFakeModel{}
	reActAgent, exporter := newTracedAgent(t, model, true, true)
	result, err := runTraceTurn(t, reActAgent, "turn-trace")
	if err != nil {
		t.Fatalf("runTraceTurn() error = %v", err)
	}
	if got := traceMessageText(result.Message); got != "finished" {
		t.Fatalf("turn result = %q, want finished", got)
	}

	spans := exporter.GetSpans()
	agentSpan := requireSpan(t, spans, "agent main", "")
	stepOne := requireSpan(t, spans, "step 1", "1")
	stepTwo := requireSpan(t, spans, "step 2", "2")
	generationOne := requireSpan(t, spans, "generation llm", "1")
	generationTwo := requireSpan(t, spans, "generation llm", "2")
	toolSpan := requireSpan(t, spans, "tool echo", "")

	requireParent(t, agentSpan, stepOne)
	requireParent(t, stepOne, generationOne)
	requireParent(t, stepOne, toolSpan)
	requireParent(t, agentSpan, stepTwo)
	requireParent(t, stepTwo, generationTwo)
	for _, span := range spans {
		if span.SpanContext.TraceID() != agentSpan.SpanContext.TraceID() {
			t.Fatalf(
				"span %q trace ID = %s, want %s",
				span.Name,
				span.SpanContext.TraceID(),
				agentSpan.SpanContext.TraceID(),
			)
		}
	}

	requireStringAttribute(t, agentSpan, attrObservationType, observationTypeAgent)
	requireStringAttribute(t, stepOne, attrObservationType, observationTypeChain)
	requireStringAttribute(
		t,
		generationOne,
		attrObservationType,
		observationTypeGeneration,
	)
	requireStringAttribute(t, toolSpan, attrObservationType, observationTypeTool)
	requireStringAttribute(t, agentSpan, attrLangfuseSessionID, "session-root")
	requireStringAttribute(t, generationTwo, attrSessionID, "session-root")
	requireStringAttribute(t, agentSpan, attrTraceName, "turn 2")

	generationInput, ok := stringAttribute(generationOne, attrObservationInput)
	if !ok {
		t.Fatal("generation input attribute is missing")
	}
	for _, expected := range []string{
		"You are a test agent.",
		"hello",
		`"tools"`,
		`"max_tokens":1024`,
	} {
		if !strings.Contains(generationInput, expected) {
			t.Fatalf("generation input does not contain %q: %s", expected, generationInput)
		}
	}
	generationOutput, ok := stringAttribute(generationOne, attrObservationOutput)
	if !ok || !strings.Contains(generationOutput, `"tool_calls"`) {
		t.Fatalf("generation output = %q, want tool call", generationOutput)
	}
	toolInput, ok := stringAttribute(toolSpan, attrObservationInput)
	if !ok || !strings.Contains(toolInput, `"value":"hello"`) {
		t.Fatalf("tool input = %q, want hello argument", toolInput)
	}
	toolOutput, ok := stringAttribute(toolSpan, attrObservationOutput)
	if !ok || !strings.Contains(toolOutput, `"content":"hello"`) {
		t.Fatalf("tool output = %q, want hello result", toolOutput)
	}
	if got := intAttribute(generationOne, attrGenAIUsageInputTokens); got != 10 {
		t.Fatalf("input tokens = %d, want 10", got)
	}
	if got := intAttribute(generationOne, attrGenAIUsageOutputTokens); got != 2 {
		t.Fatalf("output tokens = %d, want 2", got)
	}

	completionStart, ok := stringAttribute(
		generationOne,
		attrObservationCompletionStartTime,
	)
	if !ok {
		t.Fatal("completion start time is missing")
	}
	started, err := time.Parse(time.RFC3339Nano, completionStart)
	if err != nil {
		t.Fatalf("completion start time parse error = %v", err)
	}
	if started.Before(generationOne.StartTime) || started.After(generationOne.EndTime) {
		t.Fatalf(
			"completion start time = %s, span range = %s..%s",
			started,
			generationOne.StartTime,
			generationOne.EndTime,
		)
	}
}

// TestTracingMiddlewareCanDisableContentCapture 验证关闭内容采集后仍保留层级、
// 模型和用量，但不写入提示词或输出。
func TestTracingMiddlewareCanDisableContentCapture(t *testing.T) {
	model := &traceFakeModel{}
	reActAgent, exporter := newTracedAgent(t, model, false, true)
	if _, err := runTraceTurn(t, reActAgent, "turn-no-content"); err != nil {
		t.Fatalf("runTraceTurn() error = %v", err)
	}

	spans := exporter.GetSpans()
	generation := requireSpan(t, spans, "generation llm", "1")
	if _, ok := stringAttribute(generation, attrObservationInput); ok {
		t.Fatal("generation input attribute is present with content capture disabled")
	}
	if _, ok := stringAttribute(generation, attrObservationOutput); ok {
		t.Fatal("generation output attribute is present with content capture disabled")
	}
	requireStringAttribute(t, generation, attrLangfuseSessionID, "session-root")
	if got := intAttribute(generation, attrGenAIUsageInputTokens); got != 10 {
		t.Fatalf("input tokens = %d, want 10", got)
	}
}

// TestTracingMiddlewareRecordsModelError 验证模型失败会写入 generation、
// chain 和 Agent span 的错误状态。
func TestTracingMiddlewareRecordsModelError(t *testing.T) {
	model := &traceFakeModel{failure: errors.New("provider unavailable")}
	reActAgent, exporter := newTracedAgent(t, model, true, false)
	if _, err := runTraceTurn(t, reActAgent, "turn-error"); err == nil {
		t.Fatal("runTraceTurn() error = nil, want provider failure")
	}

	spans := exporter.GetSpans()
	agentSpan := requireSpan(t, spans, "agent main", "")
	stepSpan := requireSpan(t, spans, "step 1", "1")
	generation := requireSpan(t, spans, "generation llm", "1")
	for _, span := range []*tracetest.SpanStub{agentSpan, stepSpan, generation} {
		if span.Status.Code != codes.Error {
			t.Fatalf("span %q status = %s, want error", span.Name, span.Status.Code)
		}
		requireStringAttribute(
			t,
			span,
			attrObservationLevel,
			observationLevelError,
		)
	}
}

// TestTracingMiddlewareGivesChildAgentOwnTrace 验证子 Agent 使用独立 trace，
// 并在 metadata 里保留父链路信息。
func TestTracingMiddlewareGivesChildAgentOwnTrace(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	t.Cleanup(func() {
		_ = tracerProvider.Shutdown(context.Background())
	})
	tracer := tracerProvider.Tracer("test")
	middleware := newMiddleware(tracer, false)

	ctx, parentSpan := tracer.Start(context.Background(), "tool subagent")
	ctx = context.WithValue(ctx, rootTraceContextKey{}, rootTrace{
		sessionID:    "root-session",
		turnID:       "root-turn",
		turnSequence: 3,
		agentType:    domain.AgentTypeMain,
	})
	turn := middleware.WrapTurn(func(
		context.Context,
		*agent.TurnContext,
		domain.TurnInput,
	) (domain.TurnResult, error) {
		return domain.TurnResult{}, nil
	})
	_, err := turn(
		ctx,
		&agent.TurnContext{
			TurnID:       "child-turn",
			SessionID:    "child-session",
			AgentType:    domain.AgentTypeSub,
			ParentTurnID: "root-turn",
			TurnSequence: 1,
		},
		domain.TurnInput{
			Messages: []domain.Message{
				{
					Role:  domain.RoleUser,
					Parts: []domain.ContentPart{domain.TextPart{Text: "child task"}},
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("child turn error = %v", err)
	}
	parentSpan.End()

	child := requireSpan(t, exporter.GetSpans(), "agent sub", "")
	if child.SpanContext.TraceID() == parentSpan.SpanContext().TraceID() {
		t.Fatal("child trace id matches the parent trace, want an independent trace")
	}
	if child.Parent.IsValid() {
		t.Fatalf("child parent = %s, want a new root span", child.Parent.SpanID())
	}
	requireStringAttribute(t, child, attrLangfuseSessionID, "child-session")
	requireStringAttribute(
		t,
		child,
		attrTraceMetadataPrefix+"egent_root_turn_id",
		"child-turn",
	)
	requireStringAttribute(
		t,
		child,
		attrTraceMetadataPrefix+"egent_parent_turn_id",
		"root-turn",
	)
	requireStringAttribute(
		t,
		child,
		attrTraceMetadataPrefix+"egent_parent_session_id",
		"root-session",
	)
	requireStringAttribute(
		t,
		child,
		attrObservationMetadataPrefix+"egent_session_id",
		"child-session",
	)
}

// traceFakeModel 是两步骤的测试模型，第一步调用工具，第二步完成回答。
type traceFakeModel struct {
	// mu 保护调用次数。
	mu sync.Mutex
	// calls 记录已经开始的模型调用次数。
	calls int
	// failure 非空时模拟提供商错误。
	failure error
}

// Generate 执行非流式调用；测试只使用流式接口。
func (m *traceFakeModel) Generate(
	context.Context,
	domain.LLMRequest,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, errors.New("Generate should not be called")
}

// Stream 执行两步骤的流式测试响应。
func (m *traceFakeModel) Stream(
	_ context.Context,
	_ domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	m.mu.Lock()
	m.calls++
	call := m.calls
	failure := m.failure
	m.mu.Unlock()
	if failure != nil {
		return domain.LLMResponse{}, failure
	}

	if call == 1 {
		if onDelta != nil {
			if err := onDelta(domain.LLMDelta{Text: "checking"}); err != nil {
				return domain.LLMResponse{}, err
			}
		}
		return domain.LLMResponse{
			ID: "response-1",
			Message: domain.Message{
				Role: domain.RoleAssistant,
				Parts: []domain.ContentPart{
					domain.ToolCallPart{
						CallID:    "call-1",
						Name:      "echo",
						Arguments: json.RawMessage(`{"value":"hello"}`),
					},
				},
			},
			StopReason: domain.LLMStopReasonToolCalls,
			Usage: domain.LLMUsage{
				InputTokens:       10,
				OutputTokens:      2,
				TotalTokens:       12,
				CachedInputTokens: 3,
			},
		}, nil
	}

	if onDelta != nil {
		if err := onDelta(domain.LLMDelta{Text: "finished"}); err != nil {
			return domain.LLMResponse{}, err
		}
	}
	return domain.LLMResponse{
		ID: "response-2",
		Message: domain.Message{
			Role:  domain.RoleAssistant,
			Parts: []domain.ContentPart{domain.TextPart{Text: "finished"}},
		},
		StopReason: domain.LLMStopReasonEndTurn,
		Usage: domain.LLMUsage{
			InputTokens:  20,
			OutputTokens: 2,
			TotalTokens:  22,
		},
	}, nil
}

// traceEchoTool 是用于验证工具 span 的回显工具。
type traceEchoTool struct{}

// Definition 返回回显工具定义。
func (traceEchoTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "echo",
		Description: "Echo a value.",
		InputSchema: json.RawMessage(
			`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`,
		),
	}
}

// Execute 解析并回显 value 参数。
func (traceEchoTool) Execute(
	_ context.Context,
	_ domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		// Value 是要回显的文本。
		Value string `json:"value"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: input.Value}
}

// IsConcurrencySafe 报告回显工具可以并发执行。
func (traceEchoTool) IsConcurrencySafe(json.RawMessage) bool {
	return true
}

// newTracedAgent 创建带观测中间件的测试 Agent。
func newTracedAgent(
	t *testing.T,
	model domain.LLM,
	captureContent bool,
	withTools bool,
) (*agent.ReActAgent, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	t.Cleanup(func() {
		_ = tracerProvider.Shutdown(context.Background())
	})

	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   128000,
			MaxOutputTokens: 4096,
		},
	})
	if err != nil {
		t.Fatalf("contextmgr.NewManager() error = %v", err)
	}

	config := agent.ReActConfig{
		Instruction:    "You are a test agent.",
		ModelName:      "test-model",
		Model:          model,
		Middlewares:    []agent.Middleware{newMiddleware(tracerProvider.Tracer("test"), captureContent)},
		ContextManager: contextManager,
		MaxTokens:      1024,
		Streaming:      true,
	}
	if withTools {
		tools, err := domain.NewToolRegistry(traceEchoTool{})
		if err != nil {
			t.Fatalf("NewToolRegistry() error = %v", err)
		}
		config.Tools = tools
	}
	reActAgent, err := agent.NewReActAgent(config)
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	return reActAgent, exporter
}

// runTraceTurn 执行一次带统一会话和轮次身份的测试轮次。
func runTraceTurn(
	t *testing.T,
	reActAgent *agent.ReActAgent,
	turnID string,
) (domain.TurnResult, error) {
	t.Helper()
	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		SessionID:    "session-root",
		TurnID:       turnID,
		TurnSequence: 2,
		AgentType:    domain.AgentTypeMain,
		Messages: []domain.Message{
			{
				ID:   "user-1",
				Role: domain.RoleUser,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: "hello"},
				},
			},
		},
	})
	if err != nil {
		return domain.TurnResult{}, err
	}
	return stream.Wait(context.Background())
}

// requireSpan 查找指定名称和步骤序号的 span。
func requireSpan(
	t *testing.T,
	spans tracetest.SpanStubs,
	name string,
	stepIndex string,
) *tracetest.SpanStub {
	t.Helper()
	for index := range spans {
		if spans[index].Name != name {
			continue
		}
		if stepIndex == "" {
			return &spans[index]
		}
		value, ok := stringAttribute(
			&spans[index],
			attrObservationMetadataPrefix+"egent_step_index",
		)
		if ok && value == stepIndex {
			return &spans[index]
		}
	}
	t.Fatalf("span %q with step %q not found", name, stepIndex)
	return nil
}

// requireParent 验证父 span 是给定的 Agent 或 Step span。
func requireParent(
	t *testing.T,
	parent *tracetest.SpanStub,
	child *tracetest.SpanStub,
) {
	t.Helper()
	if child.Parent.SpanID() != parent.SpanContext.SpanID() {
		t.Fatalf(
			"span %q parent = %s, want %q %s",
			child.Name,
			child.Parent.SpanID(),
			parent.Name,
			parent.SpanContext.SpanID(),
		)
	}
}

// requireStringAttribute 验证字符串属性存在且等于期望值。
func requireStringAttribute(
	t *testing.T,
	span *tracetest.SpanStub,
	key string,
	want string,
) {
	t.Helper()
	got, ok := stringAttribute(span, key)
	if !ok {
		t.Fatalf("span %q attribute %q is missing", span.Name, key)
	}
	if got != want {
		t.Fatalf("span %q attribute %q = %q, want %q", span.Name, key, got, want)
	}
}

// stringAttribute 返回 span 上的字符串属性。
func stringAttribute(span *tracetest.SpanStub, key string) (string, bool) {
	for _, item := range span.Attributes {
		if string(item.Key) == key {
			return item.Value.AsString(), true
		}
	}
	return "", false
}

// intAttribute 返回 span 上的整数属性，不存在时返回零。
func intAttribute(span *tracetest.SpanStub, key string) int64 {
	for _, item := range span.Attributes {
		if string(item.Key) == key {
			return item.Value.AsInt64()
		}
	}
	return 0
}

// traceMessageText 拼接消息中的全部文本。
func traceMessageText(message domain.Message) string {
	var builder strings.Builder
	for _, part := range message.Parts {
		switch value := part.(type) {
		case domain.TextPart:
			builder.WriteString(value.Text)
		case *domain.TextPart:
			if value != nil {
				builder.WriteString(value.Text)
			}
		}
	}
	return builder.String()
}

// 编译期检查测试模型实现领域模型接口。
var _ domain.LLM = (*traceFakeModel)(nil)

// 编译期检查测试工具实现领域工具接口。
var _ domain.Tool = traceEchoTool{}
