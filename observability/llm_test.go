package observability

import (
	"context"
	"errors"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/domain"
)

// TestWrapLLMTracesAuxiliaryGeneration 验证摘要器等旁路模型调用能生成
// generation span，并继承当前 Step 的父子关系。
func TestWrapLLMTracesAuxiliaryGeneration(t *testing.T) {
	const spanName = "generation compaction"
	exporter := tracetest.NewInMemoryExporter()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	t.Cleanup(func() {
		_ = tracerProvider.Shutdown(context.Background())
	})
	tracer := tracerProvider.Tracer("test")
	provider := &Provider{
		tracer:         tracer,
		captureContent: true,
	}

	ctx, parentSpan := tracer.Start(context.Background(), "context preparation")
	root := rootTrace{
		sessionID:    "session-root",
		turnID:       "turn-root",
		turnSequence: 1,
		agentType:    domain.AgentTypeMain,
	}
	ctx = context.WithValue(ctx, rootTraceContextKey{}, root)
	ctx = context.WithValue(ctx, traceStateContextKey{}, traceState{
		root: root,
		turn: agent.TurnContext{
			SessionID:    "session-root",
			TurnID:       "turn-root",
			TurnSequence: 1,
			AgentType:    domain.AgentTypeMain,
		},
		stepIndex: 1,
	})

	model := provider.WrapLLM(auxiliaryLLM{}, spanName)
	response, err := model.Generate(ctx, domain.LLMRequest{
		Model:              "summary-model",
		InitialInstruction: "summarize history",
		Messages: []domain.Message{
			{
				Role:  domain.RoleUser,
				Parts: []domain.ContentPart{domain.TextPart{Text: "old context"}},
			},
		},
		MaxTokens: 512,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if traceMessageText(response.Message) != "summary" {
		t.Fatalf("response = %q, want summary", traceMessageText(response.Message))
	}
	parentSpan.End()

	spans := exporter.GetSpans()
	generation := requireSpan(t, spans, spanName, "1")
	requireParent(t, &tracetest.SpanStub{
		Name:        "context preparation",
		SpanContext: parentSpan.SpanContext(),
	}, generation)
	generationCount := 0
	for _, span := range spans {
		if span.Name == spanName {
			generationCount++
		}
	}
	if generationCount != 1 {
		t.Fatalf("generation count = %d, want 1", generationCount)
	}
	input, ok := stringAttribute(generation, attrObservationInput)
	if !ok || !strings.Contains(input, "summarize history") {
		t.Fatalf("generation input = %q", input)
	}
	output, ok := stringAttribute(generation, attrObservationOutput)
	if !ok || !strings.Contains(output, "summary") {
		t.Fatalf("generation output = %q", output)
	}
}

// auxiliaryLLM 是旁路模型调用测试使用的固定响应模型。
type auxiliaryLLM struct{}

// Generate 返回固定的摘要文本。
func (auxiliaryLLM) Generate(
	context.Context,
	domain.LLMRequest,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{
		Message: domain.Message{
			Role:  domain.RoleAssistant,
			Parts: []domain.ContentPart{domain.TextPart{Text: "summary"}},
		},
		StopReason: domain.LLMStopReasonEndTurn,
		Usage: domain.LLMUsage{
			InputTokens:  5,
			OutputTokens: 2,
			TotalTokens:  7,
		},
	}, nil
}

// Stream 报告旁路测试不应使用流式调用。
func (auxiliaryLLM) Stream(
	context.Context,
	domain.LLMRequest,
	domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, errors.New("Stream should not be called")
}

// 编译期检查测试旁路模型实现领域模型接口。
var _ domain.LLM = auxiliaryLLM{}
