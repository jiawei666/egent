package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
)

const defaultMaxSteps = 20

// ReActConfig configures the built-in ReAct agent.
type ReActConfig struct {
	Name        string
	Description string
	Instruction string
	Model       domain.LLM
	Tools       *domain.ToolRegistry
	Middlewares []Middleware
	MaxSteps    int
	Streaming   bool
}

// ReActAgent executes the ReAct loop and emits turn events.
type ReActAgent struct {
	config ReActConfig
}

var _ Agent = (*ReActAgent)(nil)

func NewReActAgent(config ReActConfig) (*ReActAgent, error) {
	if config.Name == "" {
		return nil, fmt.Errorf("agent: name is required")
	}
	if config.Model == nil {
		return nil, fmt.Errorf("agent: model is required")
	}
	if config.MaxSteps < 0 {
		return nil, fmt.Errorf("agent: max steps must not be negative")
	}
	if config.MaxSteps == 0 {
		config.MaxSteps = defaultMaxSteps
	}
	for index, middleware := range config.Middlewares {
		if middleware == nil {
			return nil, fmt.Errorf("agent: middleware %d is nil", index)
		}
	}
	return &ReActAgent{config: config}, nil
}

func (a *ReActAgent) Name() string {
	return a.config.Name
}

func (a *ReActAgent) Description() string {
	return a.config.Description
}

func (a *ReActAgent) Turn(
	ctx context.Context,
	input domain.TurnInput,
) (*EventStream, error) {
	if len(input.Messages) == 0 {
		return nil, fmt.Errorf("agent: at least one input message is required")
	}

	turnID := newID("turn")
	turnCtx, stream, writer := newEventStream(ctx, turnID)
	writer.emit(domain.TurnEvent{Type: domain.EventTurnStarted})

	go func() {
		defer writer.close()
		defer stream.Close()

		turnContext := &TurnContext{
			TurnID:    turnID,
			SessionID: firstSessionID(input.Messages),
			AgentName: a.config.Name,
		}
		turn := wrapTurn(a.config.Middlewares, a.reActTurn(writer))
		result, err := turn(turnCtx, turnContext, input)
		if err != nil {
			writer.fail(err)
			return
		}
		writer.complete(result)
	}()

	return stream, nil
}

func (a *ReActAgent) reActTurn(writer *eventWriter) TurnFunc {
	return func(
		ctx context.Context,
		turnContext *TurnContext,
		input domain.TurnInput,
	) (domain.TurnResult, error) {
		messages := cloneMessages(input.Messages)
		var totalUsage domain.LLMUsage
		var tools []domain.ToolDefinition
		if a.config.Tools != nil {
			tools = a.config.Tools.Definitions()
		}

		modelCall := wrapModel(a.config.Middlewares, a.modelCall(writer))
		toolCall := wrapTool(a.config.Middlewares, a.toolCall())

		for step := 1; step <= a.config.MaxSteps; step++ {
			writer.emit(domain.TurnEvent{
				Type:      domain.EventStepStarted,
				StepIndex: step,
			})

			response, err := modelCall(
				ctx,
				domain.LLMRequest{
					InitialInstruction: a.config.Instruction,
					Messages:           cloneMessages(messages),
					Tools:              tools,
				},
				func(delta domain.LLMDelta) error {
					if delta.Text == "" && delta.Reasoning == "" {
						return nil
					}
					ok := writer.emit(domain.TurnEvent{
						Type:      domain.EventModelDelta,
						StepIndex: step,
						Delta:     &delta,
					})
					if ok {
						return nil
					}
					if err := ctx.Err(); err != nil {
						return err
					}
					return context.Canceled
				},
			)
			if err != nil {
				callErr := fmt.Errorf("agent: model call: %w", err)
				writer.emit(domain.TurnEvent{
					Type:      domain.EventStepFailed,
					StepIndex: step,
					Err:       callErr,
				})
				return domain.TurnResult{}, callErr
			}
			addUsage(&totalUsage, response.Usage)

			assistant := cloneMessage(response.Message)
			messages = append(messages, assistant)
			assistantCopy := cloneMessage(assistant)
			writer.emit(domain.TurnEvent{
				Type:      domain.EventModelCompleted,
				StepIndex: step,
				Message:   &assistantCopy,
			})

			calls := toolCalls(assistant)
			if len(calls) == 0 {
				writer.emit(domain.TurnEvent{
					Type:      domain.EventStepCompleted,
					StepIndex: step,
				})
				return domain.TurnResult{
					Message: assistant,
					Usage:   totalUsage,
				}, nil
			}

			results := make([]domain.ToolResultPart, 0, len(calls))
			for _, call := range calls {
				callCopy := call
				// 发送工具调用开始事件
				writer.emit(domain.TurnEvent{
					Type:      domain.EventToolStarted,
					StepIndex: step,
					ToolCall:  &callCopy,
				})
				result := toolCall(ctx, call)
				resultCopy := result
				// 发送工具调用完成事件
				writer.emit(domain.TurnEvent{
					Type:       domain.EventToolCompleted,
					StepIndex:  step,
					ToolCall:   &callCopy,
					ToolResult: &resultCopy,
				})
				results = append(results, domain.ToolResultPart{
					CallID:  call.CallID,
					Content: result.Content,
					IsError: result.IsError,
				})
			}

			messages = append(messages, domain.Message{
				ID:        newID("tool"),
				SessionID: turnContext.SessionID,
				Role:      domain.RoleTool,
				Parts:     toolResultParts(results),
				CreatedAt: time.Now(),
			})

			writer.emit(domain.TurnEvent{
				Type:      domain.EventStepCompleted,
				StepIndex: step,
			})
		}

		return domain.TurnResult{}, fmt.Errorf(
			"agent: exceeded max steps (%d)",
			a.config.MaxSteps,
		)
	}
}

func (a *ReActAgent) modelCall(writer *eventWriter) ModelFunc {
	return func(
		ctx context.Context,
		request domain.LLMRequest,
		onDelta domain.LLMStreamHandler,
	) (domain.LLMResponse, error) {
		if a.config.Streaming {
			return a.config.Model.Stream(ctx, request, onDelta)
		}
		return a.config.Model.Generate(ctx, request)
	}
}

func (a *ReActAgent) toolCall() ToolFunc {
	return func(ctx context.Context, call domain.ToolCallPart) (result domain.ToolResult) {
		defer func() {
			if recovered := recover(); recovered != nil {
				result = domain.ToolResult{
					Content: fmt.Sprintf(
						"tool %q panicked: %v",
						call.Name,
						recovered,
					),
					IsError: true,
				}
			}
		}()

		if a.config.Tools == nil {
			return domain.ToolResult{
				Content: fmt.Sprintf("tool %q is unavailable", call.Name),
				IsError: true,
			}
		}
		return a.config.Tools.Execute(ctx, call.Name, call.Arguments)
	}
}

func toolCalls(message domain.Message) []domain.ToolCallPart {
	calls := make([]domain.ToolCallPart, 0)
	for _, part := range message.Parts {
		switch value := part.(type) {
		case domain.ToolCallPart:
			calls = append(calls, value)
		case *domain.ToolCallPart:
			if value != nil {
				calls = append(calls, *value)
			}
		}
	}
	return calls
}

func toolResultParts(results []domain.ToolResultPart) []domain.ContentPart {
	parts := make([]domain.ContentPart, 0, len(results))
	for _, result := range results {
		parts = append(parts, result)
	}
	return parts
}

func addUsage(total *domain.LLMUsage, usage domain.LLMUsage) {
	total.InputTokens += usage.InputTokens
	total.OutputTokens += usage.OutputTokens
	total.TotalTokens += usage.TotalTokens
	total.CachedInputTokens += usage.CachedInputTokens
}

func cloneMessages(messages []domain.Message) []domain.Message {
	cloned := make([]domain.Message, len(messages))
	for index, message := range messages {
		cloned[index] = cloneMessage(message)
	}
	return cloned
}

func cloneMessage(message domain.Message) domain.Message {
	message.Parts = append([]domain.ContentPart(nil), message.Parts...)
	return message
}

func firstSessionID(messages []domain.Message) string {
	for _, message := range messages {
		if message.SessionID != "" {
			return message.SessionID
		}
	}
	return ""
}

func newID(prefix string) string {
	var value [12]byte
	if _, err := rand.Read(value[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(value[:])
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}
