package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jiawei666/egent/application/model"
	"github.com/jiawei666/egent/application/tool"
	agentloop "github.com/jiawei666/egent/domain/agent/loop"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convhistory "github.com/jiawei666/egent/domain/conversation/history"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

const (
	// defaultMaxParallelToolCalls 是一组并发安全工具调用的默认并发上限。
	defaultMaxParallelToolCalls = 10
)

// executedToolCall 关联一次工具调用及其执行结果。
type executedToolCall struct {
	// Call 是模型请求执行的工具调用。
	Call convmessage.ToolCallPart
	// Result 是工具返回的结果。
	Result agenttool.ToolResult
}

// ReActConfig 配置内置 ReAct Agent。
type ReActConfig struct {
	// Description 是面向调用方的 Agent 描述。
	Description string
	// Instruction 是每次模型请求使用的系统指令。
	Instruction string
	// RuntimeContext 是作为独立 user 消息发送的宿主环境和 AGENTS.md 上下文。
	RuntimeContext string
	// RuntimeContextFor 按会话工作目录重建运行时上下文；为空时始终使用
	// RuntimeContext，适用于只有单一工作目录的场景。
	RuntimeContextFor func(workingDirectory string) string
	// ModelName 是请求模型时使用的标识。
	ModelName string
	// ModelLimits 是本次轮次所用模型的窗口和输出上限。
	//
	// 零值时由上下文管理器回退到创建时的配置；运行时切换模型后，下一轮
	// 构造 Agent 时写入新值，不需要重建上下文管理器。
	ModelLimits modelcontext.ModelLimits
	// Model 是执行模型请求的语言模型实现。
	Model model.LLM
	// Tools 是当前 Agent 可调用的工具注册表。
	Tools *tool.ToolRegistry
	// Middlewares 是按注册顺序应用的中间件列表。
	Middlewares []Middleware
	// ContextManager 负责请求预算、历史投影和压缩。
	ContextManager *modelcontext.Manager
	// Summarizer 负责生成压缩摘要；为空时使用当前模型创建默认摘要器。
	Summarizer modelcontext.Summarizer
	// Messages 是消息日志的领域方法：本轮消息与工具结果经它追加进历史。
	Messages *convhistory.Messages
	// Checkpoints 是压缩检查点的领域方法。
	Checkpoints *modelcontext.Checkpoints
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
	// budget 是普通轮次的步数预算。
	budget agentloop.StepBudget
	// waitRetry 负责本实例在两次模型尝试之间的可取消等待。
	waitRetry func(context.Context, time.Duration) error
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
		config.Summarizer = NewLLMSummarizer(config.Model, config.ModelName)
	}
	budget, err := agentloop.NewStepBudget(config.StepBudgetWarnings)
	if err != nil {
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
	return &ReActAgent{config: config, budget: budget, waitRetry: waitModelRetry}, nil
}

// Description 返回 Agent 描述。
func (a *ReActAgent) Description() string {
	return a.config.Description
}

// Turn 启动一个异步 ReAct 轮次并返回单消费者事件流。
func (a *ReActAgent) Turn(
	ctx context.Context,
	input agentturn.TurnInput,
) (TurnStream, error) {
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
		inbox = agentturn.NewMessageInbox()
		input.Inbox = inbox
	}
	turnCtx, stream, writer := newEventStream(ctx, turnID)
	// 本轮新增输入跟着轮次身份一起发布：订阅者靠它看见自己没有参与提交的输入。
	writer.emit(agentturn.TurnEvent{
		Type:        agentturn.EventTurnStarted,
		NewMessages: cloneMessages(input.NewMessages),
	})

	go func() {
		defer stream.Close()
		defer writer.close()

		turnContext := &TurnContext{
			TurnID:           turnID,
			SessionID:        sessionID,
			AgentType:        input.AgentType,
			ParentTurnID:     input.ParentTurnID,
			TurnSequence:     input.TurnSequence,
			WorkingDirectory: input.WorkingDirectory,
			GoalTurn:         input.GoalTurn,
			DirectHuman:      agentturn.HasDirectHumanInput(input.NewMessages),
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
		input agentturn.TurnInput,
	) (agentturn.TurnResult, error) {
		state := &turnState{
			messages: cloneMessages(input.Messages),
			anchor:   input.ContextAnchor,
		}
		var allTools []agenttool.ToolDefinition
		if a.config.Tools != nil {
			allTools = a.config.Tools.Definitions()
		}
		loop := agentloop.NewLoop(a.budget, turnContext != nil && turnContext.GoalTurn > 0)
		var current agentloop.Step

		modelCall := wrapModel(a.config.Middlewares, a.modelCall(writer))
		toolCall := wrapTool(a.config.Middlewares, a.toolCall(turnContext))

		stepCall := wrapStep(a.config.Middlewares, func(
			ctx context.Context,
			turnContext *TurnContext,
			step int,
		) (StepResult, error) {
			execution := &stepExecution{agent: a, writer: writer, turn: turnContext, inbox: input.Inbox, state: state, modelCall: modelCall, toolCall: toolCall, index: step}
			outcome, err := loop.ExecuteStep(ctx, current, execution)
			if outcome.Done {
				outcome.Result.Model = a.config.ModelName
			}
			return outcome, err
		})
		result, err := loop.Run(allTools, func(step agentloop.Step) (StepResult, error) {
			current = step
			return stepCall(ctx, turnContext, step.Index)
		})
		if err != nil {
			return agentturn.TurnResult{}, err
		}
		if state.anchor.Valid() {
			anchor := state.anchor
			result.ContextAnchor = &anchor
		}
		return result, nil
	}
}

// stepExecution 将领域步骤接入流式模型、工具执行、历史写入和事件流。
type stepExecution struct {
	agent     *ReActAgent
	writer    *eventWriter
	turn      *TurnContext
	inbox     *agentturn.MessageInbox
	state     *turnState
	modelCall ModelFunc
	toolCall  ToolFunc
	index     int
}

// Infer 消费输入，准备历史并执行请求。请求重试沿用同一份投影。
func (e *stepExecution) Infer(ctx context.Context, current agentloop.Step) (agentloop.Inference, error) {
	a, writer, turnContext, state, modelCall, step := e.agent, e.writer, e.turn, e.state, e.modelCall, e.index
	if e.inbox != nil {
		incoming := normalizeTurnMessages(
			e.inbox.DrainNextStep(),
			turnContext,
			step,
		)
		persisted, persistErr := a.persistMessages(ctx, incoming)
		if persistErr != nil {
			callErr := fmt.Errorf("agent: persist inbox messages: %w", persistErr)
			writer.emit(agentturn.TurnEvent{
				Type:      agentturn.EventStepFailed,
				StepIndex: step,
				Err:       callErr,
			})
			return agentloop.Inference{}, callErr
		}
		state.messages = append(state.messages, persisted...)
		for index := range persisted {
			injected := persisted[index]
			writer.emit(agentturn.TurnEvent{
				Type:      agentturn.EventInputInjected,
				StepIndex: step,
				Message:   &injected,
			})
		}
	}

	if notice := current.Notice; notice != "" {
		updated, noticeErr := a.injectNotice(
			ctx,
			writer,
			turnContext,
			step,
			notice,
			state.messages,
		)
		if noticeErr != nil {
			return agentloop.Inference{}, noticeErr
		}
		state.messages = updated
	}

	writer.emit(agentturn.TurnEvent{
		Type:      agentturn.EventStepStarted,
		StepIndex: step,
	})

	request := a.contextRequest(turnContext.WorkingDirectory, state.messages, current.Tools)
	request.ContextAnchor = state.anchor
	prepared, err := a.prepareContext(ctx, turnContext, request)
	if err != nil {
		writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventStepFailed,
			StepIndex: step,
			Err:       err,
		})
		return agentloop.Inference{}, err
	}
	a.applyPreparation(state, prepared, step, writer)

	deltas := newDeltaCoalescer(func(delta agentmodel.LLMDelta) error {
		ok := writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventModelDelta,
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
	response, err := a.callStepModel(
		ctx,
		request.WithHistory(prepared.Request),
		step,
		modelCall,
		deltas,
		writer,
	)
	if flushErr := deltas.flush(); err == nil && flushErr != nil {
		err = flushErr
	}
	if err != nil {
		callErr := fmt.Errorf("agent: model call: %w", err)
		writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventStepFailed,
			StepIndex: step,
			Err:       callErr,
		})
		return agentloop.Inference{}, callErr
	}
	a.config.ContextManager.ObserveUsage(
		prepared.EstimatedInputTokens,
		response.Usage,
	)
	if prepared.Anchor != nil && response.Usage.InputTokens > 0 {
		// 真实用量覆盖估算：锚覆盖到本次请求的可见历史末尾。
		state.anchor = *prepared.Anchor
		state.anchor.Tokens = response.Usage.InputTokens
	}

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
	writer.emit(agentturn.TurnEvent{
		Type:      agentturn.EventModelCompleted,
		StepIndex: step,
		Message:   &assistantCopy,
		Usage:     &usageCopy,
	})

	return agentloop.Inference{Message: assistant, StopReason: response.StopReason, MaxTokens: prepared.Request.MaxTokens, Usage: response.Usage}, nil
}

// RecordResponse 保持助手消息与纠错反馈的写入顺序。
func (e *stepExecution) RecordResponse(ctx context.Context, assistant convmessage.Message, recovery string) (convmessage.Message, error) {
	a, writer, turnContext, state, step := e.agent, e.writer, e.turn, e.state, e.index
	persistAssistant := len(assistant.Parts) > 0
	messagesToPersist := make([]convmessage.Message, 0, 2)
	if persistAssistant {
		messagesToPersist = append(messagesToPersist, assistant)
	}
	if recovery != "" {
		messagesToPersist = append(messagesToPersist, newRuntimeNotice(
			turnContext,
			step,
			recovery,
		))
	}
	if len(messagesToPersist) > 0 {
		savedMessages, persistErr := a.persistMessages(ctx, messagesToPersist)
		if persistErr != nil {
			callErr := fmt.Errorf(
				"agent: persist model step messages: %w",
				persistErr,
			)
			writer.emit(agentturn.TurnEvent{
				Type:      agentturn.EventStepFailed,
				StepIndex: step,
				Err:       callErr,
			})
			return convmessage.Message{}, callErr
		}
		if persistAssistant {
			// Append 保持入参顺序，assistant 是 messagesToPersist 的第一个元素。
			assistant = savedMessages[0]
		}
		state.messages = append(state.messages, savedMessages...)
	}

	return assistant, nil
}

// ExecuteTools 保存完整结果，仅把裁剪副本加入下一次推理的历史。
func (e *stepExecution) ExecuteTools(ctx context.Context, calls []convmessage.ToolCallPart) ([]convmessage.ContentPart, error) {
	a, writer, turnContext, state, toolCall, step := e.agent, e.writer, e.turn, e.state, e.toolCall, e.index
	results := a.executeToolCalls(ctx, calls, toolCall, writer, step)
	if len(results) == 0 {
		return nil, ctx.Err()
	}

	fullParts := make([]convmessage.ContentPart, 0, len(results))
	modelParts := make([]convmessage.ContentPart, 0, len(results))
	for _, result := range results {
		part := convmessage.ToolResultPart{
			CallID:       result.Call.CallID,
			Content:      result.Result.Content,
			ContentParts: cloneContentParts(result.Result.ContentParts),
			IsError:      result.Result.IsError,
		}
		fullParts = append(fullParts, part)
		admission := a.config.ContextManager.AdmitToolResult(result.Call, part)
		modelParts = append(modelParts, convmessage.ToolResultPart{
			CallID:       result.Call.CallID,
			Content:      admission.Result.Content,
			ContentParts: cloneContentParts(admission.Result.ContentParts),
			IsError:      admission.Result.IsError,
		})
	}
	fullToolMessage := convmessage.Message{
		ID:           newID("tool"),
		SessionID:    turnContext.SessionID,
		TurnID:       turnContext.TurnID,
		TurnSequence: turnContext.TurnSequence,
		StepSeq:      step,
		Role:         convmessage.RoleTool,
		Parts:        fullParts,
		CreatedAt:    time.Now(),
	}
	// 工具可能已产生副作用，轮次取消时也要限时保存实际执行的结果。
	persistCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	persistedTool, persistErr := a.persistMessages(persistCtx, []convmessage.Message{fullToolMessage})
	stop()
	if persistErr != nil {
		callErr := fmt.Errorf("agent: persist tool result: %w", persistErr)
		writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventStepFailed,
			StepIndex: step,
			Err:       callErr,
		})
		return nil, callErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(persistedTool) > 0 {
		fullToolMessage = persistedTool[0]
	}
	modelToolMessage := fullToolMessage
	modelToolMessage.Parts = modelParts
	state.messages = append(state.messages, modelToolMessage)
	return fullParts, nil
}

// StepCompleted 在步骤完成事件发出后检查插话。
func (e *stepExecution) StepCompleted() bool {
	e.writer.emit(agentturn.TurnEvent{Type: agentturn.EventStepCompleted, StepIndex: e.index})
	return e.inbox != nil && e.inbox.HasNextStep()
}

// executeToolCalls 按顺序执行独占工具，并把相邻并发安全工具组成并行批次。
func (a *ReActAgent) executeToolCalls(
	ctx context.Context,
	calls []convmessage.ToolCallPart,
	toolCall ToolFunc,
	writer *eventWriter,
	step int,
) []executedToolCall {
	results := make([]executedToolCall, 0, len(calls))

	// 并发安全判断是工具能力事实，只查一次；分批规则由领域层给出。
	safe := make([]bool, len(calls))
	for index, call := range calls {
		safe[index] = a.isConcurrencySafe(call)
	}
	for _, batch := range agenttool.Batches(safe) {
		if ctx.Err() != nil {
			break
		}
		if len(batch) == 1 {
			if result := a.executeToolCall(ctx, calls[batch[0]], toolCall, writer, step); result != nil {
				results = append(results, *result)
			}
			continue
		}
		batchCalls := calls[batch[0] : batch[0]+len(batch)]
		for _, result := range a.executeParallelToolCalls(ctx, batchCalls, toolCall, writer, step) {
			if result != nil {
				results = append(results, *result)
			}
		}
	}

	return results
}

// executeParallelToolCalls 使用信号量限制并发数并等待整批工具完成。
func (a *ReActAgent) executeParallelToolCalls(
	ctx context.Context,
	calls []convmessage.ToolCallPart,
	toolCall ToolFunc,
	writer *eventWriter,
	step int,
) []*executedToolCall {
	results := make([]*executedToolCall, len(calls))
	// 构造期已把零值归一为默认上限并拒绝负值，这里直接用配置值。
	semaphore := make(chan struct{}, a.config.MaxParallelToolCalls)

	var waitGroup sync.WaitGroup
	defer waitGroup.Wait()
	for index, call := range calls {
		select {
		case semaphore <- struct{}{}:
		case <-ctx.Done():
			return results
		}
		waitGroup.Add(1)
		go func(index int, call convmessage.ToolCallPart) {
			defer waitGroup.Done()
			defer func() { <-semaphore }()
			results[index] = a.executeToolCall(ctx, call, toolCall, writer, step)
		}(index, call)
	}
	return results
}

// executeToolCall 执行单个工具并发布开始、完成事件，取消时未启动的调用返回 nil。
func (a *ReActAgent) executeToolCall(
	ctx context.Context,
	call convmessage.ToolCallPart,
	toolCall ToolFunc,
	writer *eventWriter,
	step int,
) *executedToolCall {
	if ctx.Err() != nil {
		return nil
	}
	callCopy := call
	if !writer.emit(agentturn.TurnEvent{
		Type:      agentturn.EventToolStarted,
		StepIndex: step,
		ToolCall:  &callCopy,
	}) || ctx.Err() != nil {
		return nil
	}

	// 工具执行策略由具体工具处理，Agent 只负责传递 context。
	result := toolCall(ctx, call)
	resultCopy := result
	writer.emit(agentturn.TurnEvent{
		Type:       agentturn.EventToolCompleted,
		StepIndex:  step,
		ToolCall:   &callCopy,
		ToolResult: &resultCopy,
	})

	return &executedToolCall{
		Call:   call,
		Result: result,
	}
}

// isConcurrencySafe 查询工具注册表，判断该调用能否与其他工具并发。
func (a *ReActAgent) isConcurrencySafe(call convmessage.ToolCallPart) bool {
	return a.config.Tools != nil &&
		a.config.Tools.IsConcurrencySafe(call.Name, call.Arguments)
}

// modelCall 根据配置选择流式或非流式模型调用。
func (a *ReActAgent) modelCall(writer *eventWriter) ModelFunc {
	return func(
		ctx context.Context,
		request agentmodel.LLMRequest,
		onDelta model.LLMStreamHandler,
	) (model.LLMResponse, error) {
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
func (a *ReActAgent) callModelWithRetry(
	ctx context.Context,
	call ModelFunc,
	request agentmodel.LLMRequest,
	onDelta model.LLMStreamHandler,
	onRetry func(agentturn.ModelRetry),
) (model.LLMResponse, error) {
	if onDelta == nil {
		onDelta = func(agentmodel.LLMDelta) error { return nil }
	}

	for attempt := 1; attempt <= agentmodel.MaxAttempts; attempt++ {
		emitted := false
		response, err := call(
			ctx,
			request,
			func(delta agentmodel.LLMDelta) error {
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
			return model.LLMResponse{}, ctxErr
		}
		delay, retry := agentmodel.RetryDelay(attempt, emitted, errors.Is(err, apperrors.ErrLLMRetryable))
		if !retry {
			return response, err
		}

		if onRetry != nil {
			onRetry(agentturn.ModelRetry{
				Attempt:     attempt + 1,
				MaxAttempts: agentmodel.MaxAttempts,
				Delay:       delay,
				Err:         err,
			})
		}
		if err := a.waitRetry(ctx, delay); err != nil {
			return model.LLMResponse{}, err
		}
	}
	return model.LLMResponse{}, fmt.Errorf("agent: model retry loop ended unexpectedly")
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
	execution := tool.ToolExecutionContext{}
	if turnContext != nil {
		execution = tool.ToolExecutionContext{
			TurnID:           turnContext.TurnID,
			SessionID:        turnContext.SessionID,
			IsSubagent:       turnContext.AgentType == agentsession.AgentTypeSub,
			ParentTurnID:     turnContext.ParentTurnID,
			WorkingDirectory: turnContext.WorkingDirectory,
			DirectHuman:      turnContext.DirectHuman,
			GoalTurn:         turnContext.GoalTurn,
		}
	}

	return func(ctx context.Context, call convmessage.ToolCallPart) (result agenttool.ToolResult) {
		defer func() {
			if recovered := recover(); recovered != nil {
				result = agenttool.ToolResult{
					CallID: call.CallID,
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
			return agenttool.ToolResult{
				CallID:  call.CallID,
				Content: fmt.Sprintf("tool %q is unavailable", call.Name),
				IsError: true,
			}
		}
		result = a.config.Tools.Execute(ctx, execution, call.Name, call.Arguments)
		// 结果带上调用标识：事件流靠它把调用与结果配成一对。
		result.CallID = call.CallID
		return result
	}
}

// cloneContentParts 复制内容分段切片，避免工具结果和持久化消息共享可变状态。
func cloneContentParts(parts []convmessage.ContentPart) []convmessage.ContentPart {
	if len(parts) == 0 {
		return nil
	}
	return append([]convmessage.ContentPart(nil), parts...)
}

// normalizeTurnMessages 为注入消息补齐标识、轮次归属、步骤序号和时间。
func normalizeTurnMessages(
	messages []convmessage.Message,
	turnContext *TurnContext,
	step int,
) []convmessage.Message {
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

// persistMessages 经消息日志的领域方法持久化本轮消息。
//
// 未接入仓储时直接返回原消息，便于无持久化的独立运行。
func (a *ReActAgent) persistMessages(
	ctx context.Context,
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	if len(messages) == 0 || !a.config.Messages.Persistent() {
		return messages, nil
	}
	persisted, err := a.config.Messages.Append(ctx, messages)
	if err != nil {
		return nil, err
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
func cloneMessages(messages []convmessage.Message) []convmessage.Message {
	cloned := make([]convmessage.Message, len(messages))
	for index, message := range messages {
		cloned[index] = cloneMessage(message)
	}
	return cloned
}

// cloneMessage 复制单条消息的分段切片。
func cloneMessage(message convmessage.Message) convmessage.Message {
	message.Parts = append([]convmessage.ContentPart(nil), message.Parts...)
	return message
}

// firstSessionID 返回消息列表中第一个非空会话标识。
func firstSessionID(messages []convmessage.Message) string {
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
