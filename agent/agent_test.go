package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/jiawei666/egent/domain"
)

type fakeLLM struct {
	generate     func(context.Context, domain.LLMRequest) (domain.LLMResponse, error)
	stream       func(context.Context, domain.LLMRequest, domain.LLMStreamHandler) (domain.LLMResponse, error)
	streamCalled bool
}

func (f *fakeLLM) Generate(
	ctx context.Context,
	request domain.LLMRequest,
) (domain.LLMResponse, error) {
	return f.generate(ctx, request)
}

func (f *fakeLLM) Stream(
	ctx context.Context,
	request domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	f.streamCalled = true
	return f.stream(ctx, request, onDelta)
}

func TestReActAgentStreamsDeltasAndCompletes(t *testing.T) {
	t.Parallel()

	model := &fakeLLM{
		stream: func(
			_ context.Context,
			_ domain.LLMRequest,
			onDelta domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			if err := onDelta(domain.LLMDelta{Text: "hello "}); err != nil {
				return domain.LLMResponse{}, err
			}
			if err := onDelta(domain.LLMDelta{Text: "world"}); err != nil {
				return domain.LLMResponse{}, err
			}
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   "assistant-1",
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						domain.TextPart{Text: "hello world"},
					},
				},
				StopReason: domain.LLMStopReasonEndTurn,
				Usage: domain.LLMUsage{
					InputTokens:  3,
					OutputTokens: 2,
					TotalTokens:  5,
				},
			}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:      "writer",
		Model:     model,
		Streaming: true,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		Messages: []domain.Message{
			userMessage("write a greeting"),
		},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}

	var (
		deltas          []string
		completedEvents int
		lastSequence    uint64
		turnID          string
		eventTypes      []domain.TurnEventType
		stepIndexes     []int
	)
	for {
		event, err := stream.Recv(context.Background())
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("Recv() error = %v", err)
		}
		if event.Sequence != lastSequence+1 {
			t.Fatalf("sequence = %d, want %d", event.Sequence, lastSequence+1)
		}
		lastSequence = event.Sequence
		eventTypes = append(eventTypes, event.Type)
		stepIndexes = append(stepIndexes, event.StepIndex)
		if turnID == "" {
			turnID = event.TurnID
		} else if event.TurnID != turnID {
			t.Fatalf("TurnID = %q, want %q", event.TurnID, turnID)
		}
		switch event.Type {
		case domain.EventModelDelta:
			deltas = append(deltas, event.Delta.Text)
		case domain.EventTurnCompleted:
			completedEvents++
			if event.Result == nil {
				t.Fatal("completed event has nil result")
			}
			if got := messageText(event.Result.Message); got != "hello world" {
				t.Fatalf("result text = %q, want %q", got, "hello world")
			}
		}
	}

	if !reflect.DeepEqual(deltas, []string{"hello ", "world"}) {
		t.Fatalf("deltas = %#v, want %#v", deltas, []string{"hello ", "world"})
	}
	if completedEvents != 1 {
		t.Fatalf("completed events = %d, want 1", completedEvents)
	}
	if want := []domain.TurnEventType{
		domain.EventTurnStarted,
		domain.EventStepStarted,
		domain.EventModelDelta,
		domain.EventModelDelta,
		domain.EventModelCompleted,
		domain.EventStepCompleted,
		domain.EventTurnCompleted,
	}; !reflect.DeepEqual(eventTypes, want) {
		t.Fatalf("event types = %#v, want %#v", eventTypes, want)
	}
	if want := []int{0, 1, 1, 1, 1, 1, 0}; !reflect.DeepEqual(stepIndexes, want) {
		t.Fatalf("step indexes = %#v, want %#v", stepIndexes, want)
	}
}

func TestReActAgentNonStreamingUsesGenerate(t *testing.T) {
	t.Parallel()

	model := &fakeLLM{
		generate: func(
			_ context.Context,
			_ domain.LLMRequest,
		) (domain.LLMResponse, error) {
			return textResponse("done"), nil
		},
		stream: func(
			context.Context,
			domain.LLMRequest,
			domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			t.Fatal("Stream should not be called when Streaming is false")
			return domain.LLMResponse{}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:  "writer",
		Model: model,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		Messages: []domain.Message{userMessage("hi")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if messageText(result.Message) != "done" {
		t.Fatalf("result text = %q, want %q", messageText(result.Message), "done")
	}
	if model.streamCalled {
		t.Fatal("Stream was called")
	}
}

func TestReActAgentExecutesToolsAndMiddlewareInOrder(t *testing.T) {
	t.Parallel()

	callCount := 0
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			_ domain.LLMRequest,
		) (domain.LLMResponse, error) {
			callCount++
			if callCount == 1 {
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "assistant-tool",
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
				}, nil
			}
			return textResponse("tool finished"), nil
		},
		stream: func(
			context.Context,
			domain.LLMRequest,
			domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			t.Fatal("Stream should not be called")
			return domain.LLMResponse{}, nil
		},
	}
	tools, err := domain.NewToolRegistry(echoTool{})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}

	var order []string
	middlewareA := &recordingMiddleware{name: "A", order: &order}
	middlewareB := &recordingMiddleware{name: "B", order: &order}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:        "worker",
		Model:       model,
		Tools:       tools,
		Middlewares: []Middleware{middlewareA, middlewareB},
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		Messages: []domain.Message{userMessage("use echo")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	want := []string{
		"A:turn:before",
		"B:turn:before",
		"A:model:before",
		"B:model:before",
		"B:model:after",
		"A:model:after",
		"A:tool:before",
		"B:tool:before",
		"B:tool:after",
		"A:tool:after",
		"A:model:before",
		"B:model:before",
		"B:model:after",
		"A:model:after",
		"B:turn:after",
		"A:turn:after",
	}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("middleware order = %#v, want %#v", order, want)
	}
}

func TestReActAgentEmitsFailedTerminal(t *testing.T) {
	t.Parallel()

	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			return domain.LLMResponse{}, errors.New("provider failed")
		},
		stream: func(
			context.Context,
			domain.LLMRequest,
			domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			return domain.LLMResponse{}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{Name: "worker", Model: model})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		Messages: []domain.Message{userMessage("hi")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}

	var (
		stepFailedEvents int
		turnFailedEvents int
		completedEvents  int
		lastSequence     uint64
		terminalErr      error
		eventTypes       []domain.TurnEventType
	)
	for {
		event, recvErr := stream.Recv(context.Background())
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			t.Fatalf("Recv() error = %v", recvErr)
		}
		if event.Sequence != lastSequence+1 {
			t.Fatalf("sequence = %d, want %d", event.Sequence, lastSequence+1)
		}
		lastSequence = event.Sequence
		eventTypes = append(eventTypes, event.Type)
		switch event.Type {
		case domain.EventStepFailed:
			stepFailedEvents++
		case domain.EventTurnFailed:
			turnFailedEvents++
			if event.Err == nil {
				t.Fatal("failed event has nil error")
			}
			terminalErr = event.Err
		case domain.EventTurnCompleted:
			completedEvents++
		}
	}
	if stepFailedEvents != 1 {
		t.Fatalf("step failed events = %d, want 1", stepFailedEvents)
	}
	if turnFailedEvents != 1 {
		t.Fatalf("turn failed events = %d, want 1", turnFailedEvents)
	}
	if completedEvents != 0 {
		t.Fatalf("completed events = %d, want 0", completedEvents)
	}
	if terminalErr == nil || terminalErr.Error() != "agent: model call: provider failed" {
		t.Fatalf("terminal error = %v", terminalErr)
	}
	if want := []domain.TurnEventType{
		domain.EventTurnStarted,
		domain.EventStepStarted,
		domain.EventStepFailed,
		domain.EventTurnFailed,
	}; !reflect.DeepEqual(eventTypes, want) {
		t.Fatalf("event types = %#v, want %#v", eventTypes, want)
	}
}

type echoTool struct{}

func (echoTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "echo",
		Description: "Echo a value.",
		InputSchema: json.RawMessage(
			`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`,
		),
	}
}

func (echoTool) Execute(
	_ context.Context,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: input.Value}
}

type recordingMiddleware struct {
	BaseMiddleware
	name  string
	order *[]string
}

func (m *recordingMiddleware) WrapTurn(next TurnFunc) TurnFunc {
	return func(
		ctx context.Context,
		turnContext *TurnContext,
		input domain.TurnInput,
	) (domain.TurnResult, error) {
		*m.order = append(*m.order, m.name+":turn:before")
		result, err := next(ctx, turnContext, input)
		*m.order = append(*m.order, m.name+":turn:after")
		return result, err
	}
}

func (m *recordingMiddleware) WrapModel(next ModelFunc) ModelFunc {
	return func(
		ctx context.Context,
		request domain.LLMRequest,
		onDelta domain.LLMStreamHandler,
	) (domain.LLMResponse, error) {
		*m.order = append(*m.order, m.name+":model:before")
		response, err := next(ctx, request, onDelta)
		*m.order = append(*m.order, m.name+":model:after")
		return response, err
	}
}

func (m *recordingMiddleware) WrapTool(next ToolFunc) ToolFunc {
	return func(ctx context.Context, call domain.ToolCallPart) domain.ToolResult {
		*m.order = append(*m.order, m.name+":tool:before")
		result := next(ctx, call)
		*m.order = append(*m.order, m.name+":tool:after")
		return result
	}
}

func userMessage(text string) domain.Message {
	return domain.Message{
		ID:   "user-1",
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: text},
		},
	}
}

func textResponse(text string) domain.LLMResponse {
	return domain.LLMResponse{
		Message: domain.Message{
			ID:   "assistant-1",
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: text},
			},
		},
		StopReason: domain.LLMStopReasonEndTurn,
	}
}

func messageText(message domain.Message) string {
	var result string
	for _, part := range message.Parts {
		switch value := part.(type) {
		case domain.TextPart:
			result += value.Text
		case *domain.TextPart:
			if value != nil {
				result += value.Text
			}
		}
	}
	return result
}
