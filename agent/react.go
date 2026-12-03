package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

const (
	// defaultMaxParallelToolCalls 是一组并发安全工具调用的默认并发上限。
	defaultMaxParallelToolCalls = 10
	// defaultModelMaxAttempts 是单次模型请求允许的最大尝试次数。
	defaultModelMaxAttempts = 3
	// defaultModelRetryDelay 是首次重试前的等待时间，后续按指数增长。
	defaultModelRetryDelay = 100 * time.Millisecond
)

// executedToolCall 关联一次工具调用及其执行结果。
type executedToolCall struct {
	// Call 是模型请求执行的工具调用。
	Call domain.ToolCallPart
	// Result 是工具返回的结果。
	Result domain.ToolResult
}

// ReActConfig 配置内置 ReAct Agent。
type ReActConfig struct {
	// Description 是面向调用方的 Agent 描述。
	Description string
	// Instruction 是每次模型请求使用的系统指令。
	Instruction string
	// RuntimeContext 是作为独立 user 消息发送的宿主环境和 AGENTS.md 上下文。
	RuntimeContext string
	// ModelName 是请求模型时使用的标识。
	ModelName string
	// Model 是执行模型请求的语言模型实现。
	Model domain.LLM
	// Tools 是当前 Agent 可调用的工具注册表。
	Tools *domain.ToolRegistry
	// Middlewares 是按注册顺序应用的中间件列表。
	Middlewares []Middleware
	// ContextManager 负责请求预算、历史投影和压缩。
	ContextManager *contextmgr.Manager
	// Summarizer 负责生成压缩摘要；为空时使用当前模型创建默认摘要器。
	Summarizer *contextmgr.LLMSummarizer
	// MessageRepository 是绑定到 Agent 实例的消息持久化依赖。
	MessageRepository domain.MessageRepository
	// CompactionRepository 是绑定到 Agent 实例的压缩检查点持久化依赖。
	CompactionRepository domain.CompactionRepository
	// StepBudgetWarnings 是轮次内触发步数提醒的阈值，按升序排列，
	// 末项是本轮的硬停点；为空时使用内置默认值。
	StepBudgetWarnings []int
	// MaxTokens 是每次主模型响应的最大输出 token 数。
	MaxTokens int
	// Streaming 决定模型调用是否启用流式增量。
	Streaming bool
	// WebSearch 决定是否向提供商请求服务端联网搜索。
	WebSearch bool
	// MaxParallelToolCalls 限制一个连续并发安全工具组的并发数。
	MaxParallelToolCalls int
}

// ReActAgent 执行 ReAct 循环并发布轮次事件。
type ReActAgent struct {
	// config 是创建时校验并补全默认值的不可变配置。
	config ReActConfig
}

var _ Agent = (*ReActAgent)(nil)

// NewReActAgent 校验配置并创建一个 ReAct Agent。
func NewReActAgent(config ReActConfig) (*ReActAgent, error) {
	if config.Model == nil {
		return nil, fmt.Errorf("agent: model is required")
	}
	if config.ContextManager == nil {
		return nil, fmt.Errorf("agent: context manager is required")
	}
	if config.Summarizer == nil {
		config.Summarizer = contextmgr.NewLLMSummarizer(config.Model, config.ModelName)
	}
	if len(config.StepBudgetWarnings) == 0 {
		config.StepBudgetWarnings = defaultStepBudgetWarnings()
	}
	if _, err := newStepBudget(config.StepBudgetWarnings); err != nil {
		return nil, err
	}
	if config.MaxTokens < 0 {
		return nil, fmt.Errorf("agent: max tokens must not be negative")
	}
	if config.MaxParallelToolCalls < 0 {
		return nil, fmt.Errorf("agent: max parallel tool calls must not be negative")
	}
	if config.MaxParallelToolCalls == 0 {
		config.MaxParallelToolCalls = defaultMaxParallelToolCalls
	}
	for index, middleware := range config.Middlewares {
		if middleware == nil {
			return nil, fmt.Errorf("agent: middleware %d is nil", index)
		}
	}
	return &ReActAgent{config: config}, nil
}

// Description 返回 Agent 描述。
func (a *ReActAgent) Description() string {
	return a.config.Description
}

// Turn 启动一个异步 ReAct 轮次并返回单消费者事件流。
func (a *ReActAgent) Turn(
	ctx context.Context,
	input domain.TurnInput,
) (*EventStream, error) {
	if input.TurnID == "" {
		return nil, fmt.Errorf("agent: turn id is required")
	}
	if len(input.Messages) == 0 {
		return nil, fmt.Errorf("agent: at least one input message is required")
	}

	turnID := input.TurnID
	sessionID := input.SessionID
	if sessionID == "" {
		sessionID = firstSessionID(input.Messages)
	}
	inbox := input.Inbox
	if inbox == nil {
		inbox = domain.NewMessageInbox()
		input.Inbox = inbox
	}
	turnCtx, stream, writer := newEventStream(ctx, turnID)
	writer.emit(domain.TurnEvent{Type: domain.EventTurnStarted})

	go func() {
		defer stream.Close()
		defer writer.close()

		turnContext := &TurnContext{
			TurnID:       turnID,
			SessionID:    sessionID,
			AgentType:    input.AgentType,
			ParentTurnID: input.ParentTurnID,
			TurnSequence: input.TurnSequence,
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

// reActTurn 返回包含完整模型步骤、工具执行和持久化流程的轮次函数。
func (a *ReActAgent) reActTurn(writer *eventWriter) TurnFunc {
	return func(
		ctx context.Context,
		turnContext *TurnContext,
		input domain.TurnInput,
	) (domain.TurnResult, error) {
		messages := cloneMessages(input.Messages)
		var totalUsage domain.LLMUsage
		var allTools []domain.ToolDefinition
		if a.config.Tools != nil {
			allTools = a.config.Tools.Definitions()
		}
		budget := stepBudget{warnings: a.config.StepBudgetWarnings}
		repeatTool := repeatToolGuard{}

		modelCall := wrapModel(a.config.Middlewares, a.modelCall(writer))
		toolCall := wrapTool(a.config.Middlewares, a.toolCall(turnContext))

		stepCall := wrapStep(a.config.Middlewares, func(
			ctx context.Context,
			turnContext *TurnContext,
			step int,
		) (StepResult, error) {
			if input.Inbox != nil {
				incoming := normalizeTurnMessages(
					input.Inbox.DrainNextStep(),
					turnContext,
					step,
				)
				persisted, persistErr := a.persistMessages(ctx, incoming)
				if persistErr != nil {
					callErr := fmt.Errorf("agent: persist inbox messages: %w", persistErr)
					writer.emit(domain.TurnEvent{
						Type:      domain.EventStepFailed,
						StepIndex: step,
						Err:       callErr,
					})
					return StepResult{}, callErr
				}
				messages = append(messages, persisted...)
				for index := range persisted {
					injected := persisted[index]
					writer.emit(domain.TurnEvent{
						Type:      domain.EventInputInjected,
						StepIndex: step,
						Message:   &injected,
					})
				}
				// 人类插话改变了任务上下文，跨插话的重合调用不算原地打转。
				if len(persisted) > 0 {
					repeatTool.reset()
				}
			}

			if notice := budget.notice(step); notice != "" {
				updated, noticeErr := a.injectNotice(
					ctx,
					writer,
					turnContext,
					step,
					notice,
					messages,
				)
				if noticeErr != nil {
					return StepResult{}, noticeErr
				}
				messages = updated
			}

			// 到达硬停步数时不再提供工具，让模型只能写出收尾正文。
			tools := allTools
			if budget.isFinal(step) {
				tools = nil
			}

			writer.emit(domain.TurnEvent{
				Type:      domain.EventStepStarted,
				StepIndex: step,
			})

			prepared, err := a.config.ContextManager.PrepareRequestWithCompaction(
				ctx,
				domain.LLMRequest{
					Model:              a.config.ModelName,
					InitialInstruction: a.config.Instruction,
					RuntimeContext:     a.config.RuntimeContext,
					Messages:           cloneMessages(messages),
					Tools:              tools,
					WebSearch:          a.config.WebSearch,
					MaxTokens:          a.config.MaxTokens,
				},
				a.config.Summarizer,
			)
			if err != nil {
				callErr := fmt.Errorf("agent: prepare context: %w", err)
				writer.emit(domain.TurnEvent{
					Type:      domain.EventStepFailed,
					StepIndex: step,
					Err:       callErr,
				})
				return StepResult{}, callErr
			}
			if prepared.CompactionError != nil {
				writer.emit(domain.TurnEvent{
					Type:      domain.EventContextCompactionFailed,
					StepIndex: step,
					Err:       prepared.CompactionError,
				})
			}
			if prepared.Compaction != nil {
				prepared.Compaction.SessionID = turnContext.SessionID
				prepared.Compaction.TurnID = turnContext.TurnID
				prepared.Compaction.TurnSequence = turnContext.TurnSequence
				prepared.Compaction.SummaryMessage.SessionID = turnContext.SessionID
				prepared.Compaction.SummaryMessage.TurnID = turnContext.TurnID
				prepared.Compaction.SummaryMessage.TurnSequence =
					turnContext.TurnSequence
				if a.config.CompactionRepository != nil {
					if compactErr := a.config.CompactionRepository.Append(
						ctx,
						*prepared.Compaction,
					); compactErr != nil {
						callErr := fmt.Errorf(
							"agent: persist context compaction: %w",
							compactErr,
						)
						writer.emit(domain.TurnEvent{
							Type:      domain.EventStepFailed,
							StepIndex: step,
							Err:       callErr,
						})
						return StepResult{}, callErr
					}
				}
				messages = cloneMessages(prepared.Request.Messages)
				compactionCopy := *prepared.Compaction
				writer.emit(domain.TurnEvent{
					Type:       domain.EventContextCompacted,
					StepIndex:  step,
					Compaction: &compactionCopy,
				})
			}

			deltas := newDeltaCoalescer(func(delta domain.LLMDelta) error {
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
			})
			response, err := callModelWithRetry(
				ctx,
				modelCall,
				prepared.Request,
				deltas.add,
				func(retry domain.ModelRetry) {
					retryCopy := retry
					writer.emit(domain.TurnEvent{
						Type:      domain.EventModelRetry,
						StepIndex: step,
						Retry:     &retryCopy,
					})
				},
			)
			if flushErr := deltas.flush(); err == nil && flushErr != nil {
				err = flushErr
			}
			if err != nil {
				callErr := fmt.Errorf("agent: model call: %w", err)
				writer.emit(domain.TurnEvent{
					Type:      domain.EventStepFailed,
					StepIndex: step,
					Err:       callErr,
				})
				return StepResult{}, callErr
			}
			addUsage(&totalUsage, response.Usage)
			a.config.ContextManager.ObserveUsage(
				prepared.EstimatedInputTokens,
				response.Usage,
			)

			assistant := cloneMessage(response.Message)
			assistant.ID = ensureMessageID(assistant.ID, "assistant")
			assistant.SessionID = turnContext.SessionID
			assistant.TurnID = turnContext.TurnID
			assistant.TurnSequence = turnContext.TurnSequence
			assistant.StepSeq = step
			if assistant.CreatedAt.IsZero() {
				assistant.CreatedAt = time.Now()
			}
			assistantCopy := cloneMessage(assistant)
			usageCopy := response.Usage
			writer.emit(domain.TurnEvent{
				Type:      domain.EventModelCompleted,
				StepIndex: step,
				Message:   &assistantCopy,
				Usage:     &usageCopy,
			})

			needsRecovery := shouldContinueWithModel(response.StopReason)
			persistAssistant := len(assistant.Parts) > 0
			messagesToPersist := make([]domain.Message, 0, 2)
			if persistAssistant {
				messagesToPersist = append(messagesToPersist, assistant)
			}
			// 硬停步骤不会再有下一次模型调用，写入恢复指令只会污染历史。
			if needsRecovery && !budget.isFinal(step) {
				messagesToPersist = append(messagesToPersist, newRuntimeNotice(
					turnContext,
					step,
					modelRecoveryNotice(response.StopReason, prepared.Request.MaxTokens),
				))
			}
			if len(messagesToPersist) > 0 {
				savedMessages, persistErr := a.persistMessages(ctx, messagesToPersist)
				if persistErr != nil {
					callErr := fmt.Errorf(
						"agent: persist model step messages: %w",
						persistErr,
					)
					writer.emit(domain.TurnEvent{
						Type:      domain.EventStepFailed,
						StepIndex: step,
						Err:       callErr,
					})
					return StepResult{}, callErr
				}
				if persistAssistant {
					// Append 保持入参顺序，assistant 是 messagesToPersist 的第一个元素。
					assistant = savedMessages[0]
				}
				messages = append(messages, savedMessages...)
			}

			calls := toolCalls(assistant)

			// 硬停步骤只接受收尾正文：不再执行工具，也不再发起恢复轮次。
			if budget.isFinal(step) {
				writer.emit(domain.TurnEvent{
					Type:      domain.EventStepCompleted,
					StepIndex: step,
				})
				if !hasTextPart(assistant.Parts) {
					return StepResult{}, fmt.Errorf(
						"agent: step budget exhausted (%d steps)",
						budget.hardStop(),
					)
				}
				return StepResult{
					Done: true,
					Result: domain.TurnResult{
						Message: assistant,
						Usage:   totalUsage,
					},
				}, nil
			}

			if needsRecovery || len(calls) == 0 {
				writer.emit(domain.TurnEvent{
					Type:      domain.EventStepCompleted,
					StepIndex: step,
				})
				if needsRecovery {
					// 步骤已完成，但轮次未结束；空结果让循环继续调用模型。
					return StepResult{}, nil
				}
				return StepResult{
					Done: true,
					Result: domain.TurnResult{
						Message: assistant,
						Usage:   totalUsage,
					},
				}, nil
			}

			results := a.executeToolCalls(ctx, calls, toolCall, writer, step)

			fullParts := make([]domain.ContentPart, 0, len(results))
			modelParts := make([]domain.ContentPart, 0, len(results))
			for _, result := range results {
				fullParts = append(fullParts, domain.ToolResultPart{
					CallID:       result.Call.CallID,
					Content:      result.Result.Content,
					ContentParts: cloneContentParts(result.Result.ContentParts),
					IsError:      result.Result.IsError,
				})
				admission := a.config.ContextManager.AdmitToolResult(
					result.Call,
					result.Result,
				)
				modelParts = append(modelParts, domain.ToolResultPart{
					CallID:       result.Call.CallID,
					Content:      admission.Result.Content,
					ContentParts: cloneContentParts(admission.Result.ContentParts),
					IsError:      admission.Result.IsError,
				})
			}
			fullToolMessage := domain.Message{
				ID:           newID("tool"),
				SessionID:    turnContext.SessionID,
				TurnID:       turnContext.TurnID,
				TurnSequence: turnContext.TurnSequence,
				StepSeq:      step,
				Role:         domain.RoleTool,
				Parts:        fullParts,
				CreatedAt:    time.Now(),
			}
			persistedTool, persistErr := a.persistMessages(
				ctx,
				[]domain.Message{fullToolMessage},
			)
			if persistErr != nil {
				callErr := fmt.Errorf("agent: persist tool result: %w", persistErr)
				writer.emit(domain.TurnEvent{
					Type:      domain.EventStepFailed,
					StepIndex: step,
					Err:       callErr,
				})
				return StepResult{}, callErr
			}
			if len(persistedTool) > 0 {
				fullToolMessage = persistedTool[0]
			}
			modelToolMessage := fullToolMessage
			modelToolMessage.Parts = modelParts
			messages = append(messages, modelToolMessage)

			for _, executed := range results {
				notice := repeatTool.observe(executed.Call, executed.Result)
				if notice == "" {
					continue
				}
				updated, noticeErr := a.injectNotice(
					ctx,
					writer,
					turnContext,
					step,
					notice,
					messages,
				)
				if noticeErr != nil {
					return StepResult{}, noticeErr
				}
				messages = updated
			}

			writer.emit(domain.TurnEvent{
				Type:      domain.EventStepCompleted,
				StepIndex: step,
			})
			return StepResult{}, nil
		})

		for step := 1; ; step++ {
			if step > budget.hardStop() {
				return domain.TurnResult{}, fmt.Errorf(
					"agent: step budget exhausted (%d steps)",
					budget.hardStop(),
				)
			}
			outcome, err := stepCall(ctx, turnContext, step)
			if err != nil {
				return domain.TurnResult{}, err
			}
			if outcome.Done {
				return outcome.Result, nil
			}
		}
	}
}

// executeToolCalls 按顺序执行独占工具，并把相邻并发安全工具组成并行批次。
func (a *ReActAgent) executeToolCalls(
	ctx context.Context,
	calls []domain.ToolCallPart,
	toolCall ToolFunc,
	writer *eventWriter,
	step int,
) []executedToolCall {
	results := make([]executedToolCall, len(calls))

	for start := 0; start < len(calls); {
		if !a.isConcurrencySafe(calls[start]) {
			results[start] = a.executeToolCall(ctx, calls[start], toolCall, writer, step)
			start++
			continue
		}

		end := start + 1
		for end < len(calls) && a.isConcurrencySafe(calls[end]) {
			end++
		}
		a.executeParallelToolCalls(
			ctx,
			calls[start:end],
			results[start:end],
			toolCall,
			writer,
			step,
		)
		start = end
	}

	return results
}

// executeParallelToolCalls 使用信号量限制并发数并等待整批工具完成。
func (a *ReActAgent) executeParallelToolCalls(
	ctx context.Context,
	calls []domain.ToolCallPart,
	results []executedToolCall,
	toolCall ToolFunc,
	writer *eventWriter,
	step int,
) {
	limit := a.config.MaxParallelToolCalls
	if limit <= 0 {
		limit = defaultMaxParallelToolCalls
	}
	semaphore := make(chan struct{}, limit)

	var waitGroup sync.WaitGroup
	for index, call := range calls {
		waitGroup.Add(1)
		go func(index int, call domain.ToolCallPart) {
			defer waitGroup.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			results[index] = a.executeToolCall(ctx, call, toolCall, writer, step)
		}(index, call)
	}
	waitGroup.Wait()
}

// executeToolCall 执行单个工具并发布开始、完成事件。
func (a *ReActAgent) executeToolCall(
	ctx context.Context,
	call domain.ToolCallPart,
	toolCall ToolFunc,
	writer *eventWriter,
	step int,
) executedToolCall {
	callCopy := call
	writer.emit(domain.TurnEvent{
		Type:      domain.EventToolStarted,
		StepIndex: step,
		ToolCall:  &callCopy,
	})

	// 工具执行策略由具体工具处理，Agent 只负责传递 context。
	result := toolCall(ctx, call)
	resultCopy := result
	writer.emit(domain.TurnEvent{
		Type:       domain.EventToolCompleted,
		StepIndex:  step,
		ToolCall:   &callCopy,
		ToolResult: &resultCopy,
	})

	return executedToolCall{
		Call:   call,
		Result: result,
	}
}

// isConcurrencySafe 查询工具注册表，判断该调用能否与其他工具并发。
func (a *ReActAgent) isConcurrencySafe(call domain.ToolCallPart) bool {
	return a.config.Tools != nil &&
		a.config.Tools.IsConcurrencySafe(call.Name, call.Arguments)
}

// modelCall 根据配置选择流式或非流式模型调用。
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

// callModelWithRetry 在模型调用外层执行有限重试。
//
// 仅重试提供商标记为临时的错误；一旦流式响应已经产生增量，就不再重试，
// 避免把相同内容重复输出给用户。最多执行三次总尝试。
func callModelWithRetry(
	ctx context.Context,
	call ModelFunc,
	request domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
	onRetry func(domain.ModelRetry),
) (domain.LLMResponse, error) {
	if onDelta == nil {
		onDelta = func(domain.LLMDelta) error { return nil }
	}

	for attempt := 1; attempt <= defaultModelMaxAttempts; attempt++ {
		emitted := false
		response, err := call(
			ctx,
			request,
			func(delta domain.LLMDelta) error {
				if err := onDelta(delta); err != nil {
					return err
				}
				if !deltaIsEmpty(delta) {
					emitted = true
				}
				return nil
			},
		)
		if err == nil {
			return response, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return domain.LLMResponse{}, ctxErr
		}
		if attempt == defaultModelMaxAttempts ||
			emitted ||
			!errors.Is(err, apperrors.ErrLLMRetryable) {
			return response, err
		}
		delay := modelRetryDelay(attempt)
		if onRetry != nil {
			onRetry(domain.ModelRetry{
				Attempt:     attempt + 1,
				MaxAttempts: defaultModelMaxAttempts,
				Delay:       delay,
				Err:         err,
			})
		}
		if err := waitModelRetry(ctx, delay); err != nil {
			return domain.LLMResponse{}, err
		}
	}
	return domain.LLMResponse{}, fmt.Errorf("agent: model retry loop ended unexpectedly")
}

// modelRetryDelay 返回指定失败尝试之后的下一次重试等待时间。
func modelRetryDelay(attempt int) time.Duration {
	return defaultModelRetryDelay * time.Duration(1<<(attempt-1))
}

// waitModelRetry 等待指数退避，并在轮次取消时立即返回。
func waitModelRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// toolCall 构造带 Runtime 身份和 panic 隔离的工具执行函数。
func (a *ReActAgent) toolCall(turnContext *TurnContext) ToolFunc {
	execution := domain.ToolExecutionContext{}
	if turnContext != nil {
		execution = domain.ToolExecutionContext{
			TurnID:       turnContext.TurnID,
			SessionID:    turnContext.SessionID,
			AgentType:    turnContext.AgentType,
			ParentTurnID: turnContext.ParentTurnID,
		}
	}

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
		return a.config.Tools.Execute(ctx, execution, call.Name, call.Arguments)
	}
}

// toolCalls 按顺序提取助手消息中的全部工具调用。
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

// addUsage 将一次模型用量累加到轮次总用量。
func addUsage(total *domain.LLMUsage, usage domain.LLMUsage) {
	total.InputTokens += usage.InputTokens
	total.OutputTokens += usage.OutputTokens
	total.TotalTokens += usage.TotalTokens
	total.CachedInputTokens += usage.CachedInputTokens
}

// cloneContentParts 复制内容分段切片，避免工具结果和持久化消息共享可变状态。
func cloneContentParts(parts []domain.ContentPart) []domain.ContentPart {
	if len(parts) == 0 {
		return nil
	}
	return append([]domain.ContentPart(nil), parts...)
}

// normalizeTurnMessages 为注入消息补齐标识、轮次归属、步骤序号和时间。
func normalizeTurnMessages(
	messages []domain.Message,
	turnContext *TurnContext,
	step int,
) []domain.Message {
	normalized := cloneMessages(messages)
	for index := range normalized {
		if normalized[index].ID == "" {
			normalized[index].ID = newID("message")
		}
		if turnContext != nil {
			normalized[index].SessionID = turnContext.SessionID
			normalized[index].TurnID = turnContext.TurnID
			normalized[index].TurnSequence = turnContext.TurnSequence
		}
		if normalized[index].StepSeq == 0 {
			normalized[index].StepSeq = step
		}
		if normalized[index].CreatedAt.IsZero() {
			normalized[index].CreatedAt = time.Now()
		}
	}
	return normalized
}

// persistMessages 通过 Agent 实例绑定的仓储持久化消息。
//
// 未配置消息仓储时直接返回原消息，便于无持久化的独立运行。
func (a *ReActAgent) persistMessages(
	ctx context.Context,
	messages []domain.Message,
) ([]domain.Message, error) {
	if a.config.MessageRepository == nil || len(messages) == 0 {
		return messages, nil
	}
	persisted, err := a.config.MessageRepository.Append(ctx, messages)
	if err != nil {
		return nil, err
	}
	if len(persisted) != len(messages) {
		return nil, fmt.Errorf(
			"agent: message repository returned %d messages for %d inputs",
			len(persisted),
			len(messages),
		)
	}
	return persisted, nil
}

// ensureMessageID 在标识为空时根据前缀生成新标识。
func ensureMessageID(id, prefix string) string {
	if id != "" {
		return id
	}
	return newID(prefix)
}

// cloneMessages 复制消息切片以及每条消息的分段切片。
func cloneMessages(messages []domain.Message) []domain.Message {
	cloned := make([]domain.Message, len(messages))
	for index, message := range messages {
		cloned[index] = cloneMessage(message)
	}
	return cloned
}

// cloneMessage 复制单条消息的分段切片。
func cloneMessage(message domain.Message) domain.Message {
	message.Parts = append([]domain.ContentPart(nil), message.Parts...)
	return message
}

// firstSessionID 返回消息列表中第一个非空会话标识。
func firstSessionID(messages []domain.Message) string {
	for _, message := range messages {
		if message.SessionID != "" {
			return message.SessionID
		}
	}
	return ""
}

// newID 生成带前缀的随机标识，随机源失败时回退到纳秒时间戳。
func newID(prefix string) string {
	var value [12]byte
	if _, err := rand.Read(value[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(value[:])
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}
