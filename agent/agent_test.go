package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
)

// fakeLLM 是测试用的可编程语言模型。
type fakeLLM struct {
	// generate 是 Generate 调用的函数实现。
	generate func(context.Context, domain.LLMRequest) (domain.LLMResponse, error)
	// stream 是 Stream 调用的函数实现。
	stream func(context.Context, domain.LLMRequest, domain.LLMStreamHandler) (domain.LLMResponse, error)
	// streamCalled 记录是否调用了流式接口。
	streamCalled bool
}

// Generate 调用测试配置的非流式函数。
func (f *fakeLLM) Generate(
	ctx context.Context,
	request domain.LLMRequest,
) (domain.LLMResponse, error) {
	return f.generate(ctx, request)
}

// Stream 调用测试配置的流式函数并记录调用。
func (f *fakeLLM) Stream(
	ctx context.Context,
	request domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	f.streamCalled = true
	return f.stream(ctx, request, onDelta)
}

// TestReActAgentStreamsDeltasAndCompletes 验证流式增量按顺序转发并以成功终态结束。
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
		Model:          model,
		ContextManager: newTestContextManager(t),
		Streaming:      true,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID: "turn-stream",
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
		modelUsage      *domain.LLMUsage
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
		case domain.EventModelCompleted:
			if event.Usage == nil {
				t.Fatal("model completed event has nil usage")
			}
			usage := *event.Usage
			modelUsage = &usage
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
	wantUsage := domain.LLMUsage{
		InputTokens:  3,
		OutputTokens: 2,
		TotalTokens:  5,
	}
	if modelUsage == nil || *modelUsage != wantUsage {
		t.Fatalf("model completed usage = %#v, want %#v", modelUsage, wantUsage)
	}
}

// TestReActAgentRequiresTurnID 验证缺少轮次标识时拒绝启动 Agent。
func TestReActAgentRequiresTurnID(t *testing.T) {
	t.Parallel()

	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          &fakeLLM{},
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		Messages: []domain.Message{userMessage("hi")},
	})
	if err == nil {
		stream.Close()
		t.Fatal("Turn() error = nil, want missing turn ID error")
	}
	if err.Error() != "agent: turn id is required" {
		t.Fatalf("Turn() error = %v", err)
	}
}

// TestReActAgentPassesRuntimeContextToModel 验证运行时上下文进入模型请求但不进入
// 会话消息。
func TestReActAgentPassesRuntimeContextToModel(t *testing.T) {
	t.Parallel()

	var captured domain.LLMRequest
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			captured = request
			return textResponse("done"), nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Instruction:    "system prompt",
		RuntimeContext: "runtime context",
		Model:          model,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-context",
		Messages: []domain.Message{userMessage("hello")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	for {
		_, err := stream.Recv(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Recv() error = %v", err)
		}
	}

	if captured.InitialInstruction != "system prompt" {
		t.Fatalf("initial instruction = %q", captured.InitialInstruction)
	}
	if captured.RuntimeContext != "runtime context" {
		t.Fatalf("runtime context = %q", captured.RuntimeContext)
	}
}

// TestReActAgentNonStreamingUsesGenerate 验证关闭流式后使用 Generate 接口。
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
		Model:          model,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-generate",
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

// TestReActAgentPersistsFinalAssistantOnce 验证最终助手消息只持久化一次。
func TestReActAgentPersistsFinalAssistantOnce(t *testing.T) {
	t.Parallel()

	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			return textResponse("saved"), nil
		},
	}
	messages := &captureMessageStore{}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:             model,
		ContextManager:    newTestContextManager(t),
		MessageRepository: messages,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-persist-final",
		Messages: []domain.Message{userMessage("hi")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	if len(messages.messages) != 1 {
		t.Fatalf("persisted messages = %d, want 1", len(messages.messages))
	}
	persisted := messages.messages[0]
	if persisted.Role != domain.RoleAssistant {
		t.Fatalf("persisted role = %q, want %q", persisted.Role, domain.RoleAssistant)
	}
	if got := messageText(persisted); got != "saved" {
		t.Fatalf("persisted text = %q, want saved", got)
	}
	if result.Message.Sequence != persisted.Sequence {
		t.Fatalf(
			"result sequence = %d, persisted sequence = %d",
			result.Message.Sequence,
			persisted.Sequence,
		)
	}
}

// TestReActAgentExecutesToolsAndMiddlewareInOrder 验证工具执行与中间件包裹顺序。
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
		Model:          model,
		Tools:          tools,
		Middlewares:    []Middleware{middlewareA, middlewareB},
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-tools",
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
		"A:step:before:1",
		"B:step:before:1",
		"A:model:before",
		"B:model:before",
		"B:model:after",
		"A:model:after",
		"A:tool:before",
		"B:tool:before",
		"B:tool:after",
		"A:tool:after",
		"B:step:after:1",
		"A:step:after:1",
		"A:step:before:2",
		"B:step:before:2",
		"A:model:before",
		"B:model:before",
		"B:model:after",
		"A:model:after",
		"B:step:after:2",
		"A:step:after:2",
		"B:turn:after",
		"A:turn:after",
	}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("middleware order = %#v, want %#v", order, want)
	}
}

// TestReActAgentStepMiddlewarePropagatesContext 验证步骤中间件派生的 context
// 会传递给该步骤内的模型调用。
func TestReActAgentStepMiddlewarePropagatesContext(t *testing.T) {
	t.Parallel()

	key := stepContextKey{}
	var modelContextValue string
	model := &fakeLLM{
		generate: func(
			ctx context.Context,
			_ domain.LLMRequest,
		) (domain.LLMResponse, error) {
			modelContextValue, _ = ctx.Value(key).(string)
			return textResponse("finished"), nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
		Middlewares: []Middleware{
			&stepContextMiddleware{key: key, value: "from-step"},
		},
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-step-context",
		Messages: []domain.Message{userMessage("check context")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if modelContextValue != "from-step" {
		t.Fatalf("model context value = %q, want from-step", modelContextValue)
	}
}

// TestReActAgentStepMiddlewareObservesError 验证步骤中间件能看到步骤失败。
func TestReActAgentStepMiddlewareObservesError(t *testing.T) {
	t.Parallel()

	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			return domain.LLMResponse{}, errors.New("provider failed")
		},
	}
	middleware := &stepErrorMiddleware{}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
		Middlewares:    []Middleware{middleware},
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-step-error",
		Messages: []domain.Message{userMessage("fail")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err == nil {
		t.Fatal("Wait() error = nil, want provider failure")
	}
	if middleware.calls != 1 {
		t.Fatalf("step calls = %d, want 1", middleware.calls)
	}
	if middleware.err == nil || !strings.Contains(middleware.err.Error(), "provider failed") {
		t.Fatalf("step error = %v, want provider failure", middleware.err)
	}
}

// TestReActAgentEmitsFailedTerminal 验证模型失败时产生步骤失败和轮次失败事件。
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
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-failed",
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

// TestReActAgentRecoversFromTruncatedResponse 验证截断响应不执行工具、保留安全
// 文本，并把运行时反馈交给下一次模型调用。
func TestReActAgentRecoversFromTruncatedResponse(t *testing.T) {
	t.Parallel()

	callCount := 0
	var secondRequest domain.LLMRequest
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			callCount++
			if callCount == 1 {
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "assistant-truncated",
						Role: domain.RoleAssistant,
						Parts: []domain.ContentPart{
							domain.TextPart{Text: "partial output"},
						},
					},
					StopReason: domain.LLMStopReasonMaxTokens,
				}, nil
			}
			secondRequest = request
			return textResponse("done"), nil
		},
	}
	messageStore := &captureMessageStore{}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:             model,
		ContextManager:    newTestContextManager(t),
		MessageRepository: messageStore,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-truncated",
		Messages: []domain.Message{userMessage("do not do this")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if callCount != 2 {
		t.Fatalf("model calls = %d, want 2", callCount)
	}
	if got := messageText(result.Message); got != "done" {
		t.Fatalf("result text = %q, want done", got)
	}

	var notice string
	for _, message := range secondRequest.Messages {
		if message.Role == domain.RoleUser &&
			message.Source.Kind == domain.MessageSourceAgent {
			notice = messageText(message)
		}
	}
	if !strings.Contains(notice, "output limit") ||
		!strings.Contains(notice, "did not execute any tools") {
		t.Fatalf("recovery notice = %q", notice)
	}

	if len(messageStore.messages) != 3 {
		t.Fatalf(
			"persisted messages = %d, want 3: %+v",
			len(messageStore.messages),
			messageStore.messages,
		)
	}
	truncated := messageStore.messages[0]
	if truncated.Role != domain.RoleAssistant ||
		messageText(truncated) != "partial output" {
		t.Fatalf("persisted truncated message = %+v", truncated)
	}
	if messageStore.messages[1].Role != domain.RoleUser ||
		messageStore.messages[1].Source.Kind != domain.MessageSourceAgent {
		t.Fatalf("persisted recovery notice = %+v", messageStore.messages[1])
	}
	if messageStore.messages[2].Role != domain.RoleAssistant ||
		messageText(messageStore.messages[2]) != "done" {
		t.Fatalf("persisted final message = %+v", messageStore.messages[2])
	}
}

// TestReActAgentLetsModelRecoverAcrossMultipleTruncations 验证恢复次数由模型
// 根据反馈决定，不设置独立的系统侧上限。
func TestReActAgentLetsModelRecoverAcrossMultipleTruncations(t *testing.T) {
	t.Parallel()

	callCount := 0
	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			callCount++
			if callCount > 3 {
				return textResponse("done"), nil
			}
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   "assistant-truncated",
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						domain.TextPart{Text: "partial output"},
					},
				},
				StopReason: domain.LLMStopReasonMaxTokens,
			}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-multiple-truncations",
		Messages: []domain.Message{userMessage("continue")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if got := messageText(result.Message); got != "done" {
		t.Fatalf("result text = %q, want done", got)
	}
	if callCount != 4 {
		t.Fatalf("model calls = %d, want 4", callCount)
	}
}

// TestReActAgentRecoversFromPausedResponse 验证暂停响应同样交给模型继续决策。
func TestReActAgentRecoversFromPausedResponse(t *testing.T) {
	t.Parallel()

	callCount := 0
	var notice string
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			callCount++
			if callCount == 1 {
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "assistant-paused",
						Role: domain.RoleAssistant,
						Parts: []domain.ContentPart{
							domain.TextPart{Text: "partial output"},
						},
					},
					StopReason: domain.LLMStopReasonPause,
				}, nil
			}
			for _, message := range request.Messages {
				if message.Role == domain.RoleUser &&
					message.Source.Kind == domain.MessageSourceAgent {
					notice = messageText(message)
				}
			}
			return textResponse("done"), nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-paused",
		Messages: []domain.Message{userMessage("continue")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if got := messageText(result.Message); got != "done" {
		t.Fatalf("result text = %q, want done", got)
	}
	if callCount != 2 {
		t.Fatalf("model calls = %d, want 2", callCount)
	}
	if !strings.Contains(notice, "paused before completion") {
		t.Fatalf("recovery notice = %q, want pause reason", notice)
	}
}

// TestReActAgentAdmitsLargeToolResultBeforeNextModelCall 验证大工具结果只裁剪模型视图，
// 持久化内容保持完整。
func TestReActAgentAdmitsLargeToolResultBeforeNextModelCall(t *testing.T) {
	t.Parallel()

	largeContent := strings.Repeat("x", 8_192)
	tools, err := domain.NewToolRegistry(countingTool{
		definition: domain.ToolDefinition{
			Name:        "large",
			Description: "Return a large result.",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		},
		result: domain.ToolResult{Content: largeContent},
	})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}

	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   100_000,
			MaxOutputTokens: 4_000,
		},
		ToolResultMaxBytes: 512,
	})
	if err != nil {
		t.Fatalf("contextmgr.NewManager() error = %v", err)
	}

	callCount := 0
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			callCount++
			if callCount == 1 {
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "assistant-large",
						Role: domain.RoleAssistant,
						Parts: []domain.ContentPart{
							domain.ToolCallPart{
								CallID:    "call-large",
								Name:      "large",
								Arguments: json.RawMessage(`{}`),
							},
						},
					},
					StopReason: domain.LLMStopReasonToolCalls,
				}, nil
			}

			var result string
			for _, message := range request.Messages {
				if message.Role != domain.RoleTool {
					continue
				}
				for _, part := range message.Parts {
					if value, ok := part.(domain.ToolResultPart); ok {
						result = value.Content
					}
				}
			}
			if len(result) > 512 {
				t.Fatalf("tool result to model has %d bytes, want <= 512", len(result))
			}
			if !strings.Contains(result, "result truncated") {
				t.Fatal("tool result to model has no truncation marker")
			}
			return textResponse("done"), nil
		},
	}
	messages := &captureMessageStore{}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:             model,
		Tools:             tools,
		ContextManager:    contextManager,
		MessageRepository: messages,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-large-tool",
		Messages: []domain.Message{userMessage("run large")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	var persistedToolResult string
	for _, message := range messages.messages {
		for _, part := range message.Parts {
			if result, ok := part.(domain.ToolResultPart); ok {
				persistedToolResult = result.Content
			}
		}
	}
	if persistedToolResult != largeContent {
		t.Fatalf(
			"persisted tool result has %d bytes, want full %d",
			len(persistedToolResult),
			len(largeContent),
		)
	}
}

// TestReActAgentCompactsOldHistoryBeforeModelCall 验证主模型调用前会压缩旧历史。
func TestReActAgentCompactsOldHistoryBeforeModelCall(t *testing.T) {
	t.Parallel()

	summaryCalled := false
	mainSawSummary := false
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			if isCompactionRequest(request) {
				summaryCalled = true
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "summary",
						Role: domain.RoleAssistant,
						Parts: []domain.ContentPart{
							domain.TextPart{Text: testStructuredSummary()},
						},
					},
					StopReason: domain.LLMStopReasonEndTurn,
				}, nil
			}
			for _, message := range request.Messages {
				if strings.Contains(messageText(message), contextmgr.SummaryOpenTag) {
					mainSawSummary = true
				}
			}
			return textResponse("done"), nil
		},
	}
	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   2_000,
			MaxOutputTokens: 500,
		},
		TriggerRatio:  0.5,
		HeadroomRatio: 0.1,
		RetainRatio:   0.1,
	})
	if err != nil {
		t.Fatalf("contextmgr.NewManager() error = %v", err)
	}

	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: contextManager,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	var compactedEvents int
	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID: "turn-compact",
		Messages: []domain.Message{
			{
				ID:       "old",
				Sequence: 1,
				Role:     domain.RoleUser,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: strings.Repeat("old ", 1_200)},
				},
			},
			userMessage("latest question"),
		},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	for {
		event, recvErr := stream.Recv(context.Background())
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			t.Fatalf("Recv() error = %v", recvErr)
		}
		if event.Type == domain.EventContextCompacted {
			compactedEvents++
		}
	}
	if !summaryCalled {
		t.Fatal("summary model was not called")
	}
	if !mainSawSummary {
		t.Fatal("main model request did not contain the checkpoint")
	}
	if compactedEvents != 1 {
		t.Fatalf("context compacted events = %d, want 1", compactedEvents)
	}
}

// isCompactionRequest 判断请求是否包含压缩指令。
func isCompactionRequest(request domain.LLMRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(
		messageText(request.Messages[len(request.Messages)-1]),
		"compaction engine",
	)
}

// testStructuredSummary 返回满足固定八章节格式的测试摘要。
func testStructuredSummary() string {
	return strings.Join([]string{
		"## Primary Request and Intent",
		"- test compaction",
		"## Key Technical Concepts",
		"- ReAct",
		"## Files and Code",
		"- agent/react.go",
		"## Errors and Fixes",
		"- none",
		"## Pending Jobs",
		"- none",
		"## Current Work",
		"- verifying compaction",
		"## Next Step",
		"- none",
		"## Critical Context",
		"- preserve history",
	}, "\n")
}

// countingTool 是记录执行次数并可自定义结果的测试工具。
type countingTool struct {
	// definition 是工具返回的模型定义。
	definition domain.ToolDefinition
	// result 是工具返回的结果。
	result domain.ToolResult
	// execute 是每次执行时调用的回调。
	execute func()
}

// captureMessageStore 是保存消息的测试仓储。
type captureMessageStore struct {
	// messages 保存已经追加的消息。
	messages []domain.Message
}

// Append 为消息补测试序号并保存。
func (s *captureMessageStore) Append(
	_ context.Context,
	messages []domain.Message,
) ([]domain.Message, error) {
	assigned := cloneTestMessages(messages)
	base := len(s.messages)
	for index := range assigned {
		if assigned[index].ID == "" {
			assigned[index].ID = fmt.Sprintf("captured-%d", base+index+1)
		}
		assigned[index].Sequence = int64(base + index + 1)
	}
	s.messages = append(s.messages, cloneTestMessages(assigned)...)
	return assigned, nil
}

// List 返回保存消息的副本。
func (s *captureMessageStore) List(
	_ context.Context,
	_ string,
) ([]domain.Message, error) {
	return cloneTestMessages(s.messages), nil
}

// captureCompactionStore 是保存压缩检查点的测试仓储。
type captureCompactionStore struct {
	// compactions 保存已经追加的检查点。
	compactions []domain.ContextCompaction
}

// Append 保存一个压缩检查点。
func (s *captureCompactionStore) Append(
	_ context.Context,
	compaction domain.ContextCompaction,
) error {
	s.compactions = append(s.compactions, compaction)
	return nil
}

// List 返回保存的压缩检查点副本。
func (s *captureCompactionStore) List(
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

// Definition 返回计数工具的模型定义。
func (t countingTool) Definition() domain.ToolDefinition {
	return t.definition
}

// IsConcurrencySafe 报告计数工具可并发调用。
func (t countingTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// Execute 触发计数回调并返回预设结果。
func (t countingTool) Execute(
	_ context.Context,
	_ domain.ToolExecutionContext,
	_ json.RawMessage,
) domain.ToolResult {
	if t.execute != nil {
		t.execute()
	}
	return t.result
}

// echoTool 是回显 JSON 中 value 字段的测试工具。
type echoTool struct{}

// Definition 返回回显工具的模型定义。
func (echoTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "echo",
		Description: "Echo a value.",
		InputSchema: json.RawMessage(
			`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`,
		),
	}
}

// Execute 解析并回显 value 字段。
func (echoTool) Execute(
	_ context.Context,
	_ domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		// Value 是要回显的文本值。
		Value string `json:"value"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: input.Value}
}

// IsConcurrencySafe 报告回显工具可并发调用。
func (echoTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// recordingMiddleware 记录轮次、模型和工具调用的顺序。
type recordingMiddleware struct {
	// BaseMiddleware 提供未覆盖钩子的空实现。
	BaseMiddleware
	// name 是写入调用轨迹的中间件名称。
	name string
	// order 是共享的调用顺序记录。
	order *[]string
}

// stepContextKey 是步骤 context 传播测试使用的键类型。
type stepContextKey struct{}

// stepContextMiddleware 向步骤 context 写入测试值。
type stepContextMiddleware struct {
	// BaseMiddleware 提供未覆盖钩子的空实现。
	BaseMiddleware
	// key 是要写入 context 的键。
	key any
	// value 是要写入 context 的值。
	value any
}

// WrapStep 写入测试值后执行下层步骤。
func (m *stepContextMiddleware) WrapStep(next StepFunc) StepFunc {
	return func(
		ctx context.Context,
		turnContext *TurnContext,
		stepIndex int,
	) (StepResult, error) {
		ctx = context.WithValue(ctx, m.key, m.value)
		return next(ctx, turnContext, stepIndex)
	}
}

// stepErrorMiddleware 记录步骤执行的次数和错误。
type stepErrorMiddleware struct {
	// BaseMiddleware 提供未覆盖钩子的空实现。
	BaseMiddleware
	// calls 是步骤执行次数。
	calls int
	// err 是步骤返回的错误。
	err error
}

// WrapStep 记录步骤错误后向上返回。
func (m *stepErrorMiddleware) WrapStep(next StepFunc) StepFunc {
	return func(
		ctx context.Context,
		turnContext *TurnContext,
		stepIndex int,
	) (StepResult, error) {
		m.calls++
		result, err := next(ctx, turnContext, stepIndex)
		m.err = err
		return result, err
	}
}

// WrapTurn 记录轮次调用并执行下层函数。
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

// WrapStep 记录步骤调用并执行下层函数。
func (m *recordingMiddleware) WrapStep(next StepFunc) StepFunc {
	return func(
		ctx context.Context,
		turnContext *TurnContext,
		stepIndex int,
	) (StepResult, error) {
		*m.order = append(
			*m.order,
			fmt.Sprintf("%s:step:before:%d", m.name, stepIndex),
		)
		result, err := next(ctx, turnContext, stepIndex)
		*m.order = append(
			*m.order,
			fmt.Sprintf("%s:step:after:%d", m.name, stepIndex),
		)
		return result, err
	}
}

// WrapModel 记录模型调用并执行下层函数。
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

// WrapTool 记录工具调用并执行下层函数。
func (m *recordingMiddleware) WrapTool(next ToolFunc) ToolFunc {
	return func(ctx context.Context, call domain.ToolCallPart) domain.ToolResult {
		*m.order = append(*m.order, m.name+":tool:before")
		result := next(ctx, call)
		*m.order = append(*m.order, m.name+":tool:after")
		return result
	}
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

// textResponse 构造只包含文本的助手响应。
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

// messageText 拼接消息中的全部文本分段。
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

// newTestContextManager 创建测试使用的上下文管理器。
func newTestContextManager(t *testing.T) *contextmgr.Manager {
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

// TestReActAgentEmitsInputInjectedEvent 验证收件箱输入被消费后先发布注入事件，
// 并把消息写进模型可见的请求。
func TestReActAgentEmitsInputInjectedEvent(t *testing.T) {
	t.Parallel()

	var requestTexts []string
	model := &fakeLLM{
		stream: func(
			_ context.Context,
			request domain.LLMRequest,
			_ domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			requestTexts = append(requestTexts, joinMessageTexts(request.Messages))
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   "assistant-injected",
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						domain.TextPart{Text: "done"},
					},
				},
				StopReason: domain.LLMStopReasonEndTurn,
			}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
		Streaming:      true,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	inbox := domain.NewMessageInbox()
	inbox.Push(domain.InboxNextStep, userMessage("interjected instruction"))
	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-inject",
		Messages: []domain.Message{userMessage("start")},
		Inbox:    inbox,
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}

	injected := -1
	stepStarted := -1
	index := 0
	for {
		event, recvErr := stream.Recv(context.Background())
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			t.Fatalf("Recv() error = %v", recvErr)
		}
		switch event.Type {
		case domain.EventInputInjected:
			if event.Message == nil {
				t.Fatal("injected event has no message")
			}
			if got := messageText(*event.Message); got != "interjected instruction" {
				t.Fatalf("injected text = %q, want the inbox message", got)
			}
			if event.StepIndex != 1 {
				t.Fatalf("injected step = %d, want 1", event.StepIndex)
			}
			injected = index
		case domain.EventStepStarted:
			if stepStarted < 0 {
				stepStarted = index
			}
		}
		index++
	}
	if injected < 0 {
		t.Fatal("turn did not publish an input injected event")
	}
	if stepStarted < 0 || injected > stepStarted {
		t.Fatalf("injected event index = %d, want before step started %d",
			injected, stepStarted)
	}
	if len(requestTexts) == 0 || !strings.Contains(requestTexts[0], "interjected instruction") {
		t.Fatalf("model request = %#v, want the injected message", requestTexts)
	}
}

// joinMessageTexts 把消息切片中的文本拼接成一行，用于断言请求内容。
func joinMessageTexts(messages []domain.Message) string {
	var builder strings.Builder
	for _, message := range messages {
		builder.WriteString(messageText(message))
		builder.WriteString("\n")
	}
	return builder.String()
}

// TestReActAgentRebuildsRuntimeContextPerSessionDirectory 验证跨目录会话
// 使用按工作目录重建的运行时上下文。
func TestReActAgentRebuildsRuntimeContextPerSessionDirectory(t *testing.T) {
	t.Parallel()

	var captured domain.LLMRequest
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			captured = request
			return textResponse("done"), nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Instruction:    "system prompt",
		RuntimeContext: "startup context",
		RuntimeContextFor: func(workingDirectory string) string {
			return "context for " + workingDirectory
		},
		Model:          model,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:           "turn-context-dir",
		WorkingDirectory: "/work/alpha",
		Messages:         []domain.Message{userMessage("hello")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	for {
		_, err := stream.Recv(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Recv() error = %v", err)
		}
	}

	if captured.RuntimeContext != "context for /work/alpha" {
		t.Fatalf("runtime context = %q, want per-directory context",
			captured.RuntimeContext)
	}
}

// TestReActAgentFallsBackToStartupRuntimeContext 验证构建函数返回空时回退。
func TestReActAgentFallsBackToStartupRuntimeContext(t *testing.T) {
	t.Parallel()

	reActAgent, err := NewReActAgent(ReActConfig{
		RuntimeContext: "startup context",
		RuntimeContextFor: func(string) string {
			return ""
		},
		Model:          &fakeLLM{},
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	if got := reActAgent.workingRuntimeContext("/work/alpha"); got != "startup context" {
		t.Fatalf("runtime context = %q, want startup context", got)
	}
}

// TestReActAgentConsumesInjectionBeforeFinishing 验证收尾前到达的插话不会被丢掉。
//
// 模型已经在写最终正文、步骤里没有工具调用时，如果这时收件箱来了插话，
// 轮次不能直接结束：应当再走一步，让模型把插话一并处理。
func TestReActAgentConsumesInjectionBeforeFinishing(t *testing.T) {
	t.Parallel()

	inbox := domain.NewMessageInbox()
	calls := 0
	requests := make([]string, 0, 2)
	model := &fakeLLM{
		stream: func(
			_ context.Context,
			request domain.LLMRequest,
			_ domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			calls++
			requests = append(requests, joinMessageTexts(request.Messages))
			if calls == 1 {
				// 模型正在写最终正文时到达的插话。
				inbox.Push(domain.InboxNextStep, userMessage("插一句"))
			}
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   fmt.Sprintf("assistant-%d", calls),
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						domain.TextPart{Text: fmt.Sprintf("answer %d", calls)},
					},
				},
				StopReason: domain.LLMStopReasonEndTurn,
			}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
		Streaming:      true,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-inject-finish",
		Messages: []domain.Message{userMessage("开始")},
		Inbox:    inbox,
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	var result *domain.TurnResult
	for {
		event, recvErr := stream.Recv(context.Background())
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			t.Fatalf("Recv() error = %v", recvErr)
		}
		if event.Type == domain.EventTurnCompleted {
			result = event.Result
		}
	}

	if calls != 2 {
		t.Fatalf("model calls = %d, want a follow-up step for the injection", calls)
	}
	if !strings.Contains(requests[1], "插一句") {
		t.Fatalf("second request = %q, want injected text", requests[1])
	}
	if result == nil || messageText(result.Message) != "answer 2" {
		t.Fatalf("turn result = %#v, want the follow-up answer", result)
	}
}

// TestTurnStartedCarriesNewInput 验证轮次开始事件原样带上本轮新增输入。
//
// 订阅者没有参与这些输入的提交，只能靠这个事件把它们显示出来；用户自己提交
// 的输入由前端本地回显，事件照带不误，由前端按来源自行挑选。
func TestTurnStartedCarriesNewInput(t *testing.T) {
	t.Parallel()

	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   "assistant-input",
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						domain.TextPart{Text: "done"},
					},
				},
				StopReason: domain.LLMStopReasonEndTurn,
			}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	newInput := domain.Message{
		ID:   "agent-input",
		Role: domain.RoleUser,
		Source: domain.MessageSource{
			Kind:        domain.MessageSourceSubagent,
			ChildTurnID: "child-turn",
		},
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "迟到的子代理报告"},
		},
	}
	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:      "turn-input",
		Messages:    []domain.Message{userMessage("history"), newInput},
		NewMessages: []domain.Message{newInput},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}

	first, err := stream.Recv(context.Background())
	if err != nil {
		t.Fatalf("Recv() error = %v", err)
	}
	if first.Type != domain.EventTurnStarted {
		t.Fatalf("first event = %q, want %q", first.Type, domain.EventTurnStarted)
	}
	if len(first.NewMessages) != 1 {
		t.Fatalf("turn started inputs = %d, want 1", len(first.NewMessages))
	}
	if got := messageText(first.NewMessages[0]); got != "迟到的子代理报告" {
		t.Fatalf("turn started input text = %q, want the new input", got)
	}
	if got := first.NewMessages[0].Source.Kind; got != domain.MessageSourceSubagent {
		t.Fatalf("turn started input source = %q, want %q", got, domain.MessageSourceSubagent)
	}

	for {
		if _, recvErr := stream.Recv(context.Background()); recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			t.Fatalf("Recv() error = %v", recvErr)
		}
	}
}
