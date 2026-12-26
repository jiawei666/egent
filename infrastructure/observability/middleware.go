package observability

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/application/model"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

const (
	// attrObservationType 是 Langfuse observation 类型属性。
	attrObservationType = "langfuse.observation.type"
	// attrObservationInput 是 Langfuse observation 输入属性。
	attrObservationInput = "langfuse.observation.input"
	// attrObservationOutput 是 Langfuse observation 输出属性。
	attrObservationOutput = "langfuse.observation.output"
	// attrObservationLevel 是 Langfuse observation 日志级别属性。
	attrObservationLevel = "langfuse.observation.level"
	// attrObservationStatusMessage 是 Langfuse observation 状态说明属性。
	attrObservationStatusMessage = "langfuse.observation.status_message"
	// attrObservationModelName 是 Langfuse observation 模型名称属性。
	attrObservationModelName = "langfuse.observation.model.name"
	// attrObservationCompletionStartTime 是 Langfuse 生成开始时间属性。
	attrObservationCompletionStartTime = "langfuse.observation.completion_start_time"
	// attrObservationMetadataPrefix 是 Langfuse observation metadata 属性前缀。
	attrObservationMetadataPrefix = "langfuse.observation.metadata."
	// attrTraceName 是 Langfuse trace 名称属性。
	attrTraceName = "langfuse.trace.name"
	// attrTraceMetadataPrefix 是 Langfuse trace metadata 属性前缀。
	attrTraceMetadataPrefix = "langfuse.trace.metadata."
	// attrLangfuseSessionID 是 Langfuse 兼容 session 标识属性。
	attrLangfuseSessionID = "langfuse.session.id"
	// attrSessionID 是 OTel session 标识属性。
	attrSessionID = "session.id"
	// attrGenAIConversationID 是 GenAI 会话标识属性。
	attrGenAIConversationID = "gen_ai.conversation.id"
	// attrGenAIAgentName 是 GenAI Agent 名称属性，egent 写入 Agent 类型值。
	attrGenAIAgentName = "gen_ai.agent.name"
	// attrGenAIOperationName 是 GenAI 操作名称属性。
	attrGenAIOperationName = "gen_ai.operation.name"
	// attrGenAIRequestModel 是 GenAI 请求模型属性。
	attrGenAIRequestModel = "gen_ai.request.model"
	// attrGenAIRequestMaxTokens 是 GenAI 请求输出上限属性。
	attrGenAIRequestMaxTokens = "gen_ai.request.max_tokens"
	// attrGenAIUsageInputTokens 是 GenAI 输入 token 用量属性。
	attrGenAIUsageInputTokens = "gen_ai.usage.input_tokens"
	// attrGenAIUsageOutputTokens 是 GenAI 输出 token 用量属性。
	attrGenAIUsageOutputTokens = "gen_ai.usage.output_tokens"
	// attrGenAIToolName 是 GenAI 工具名称属性。
	attrGenAIToolName = "gen_ai.tool.name"
	// attrGenAIToolCallID 是 GenAI 工具调用标识属性。
	attrGenAIToolCallID = "gen_ai.tool.call_id"
)

const (
	// observationTypeAgent 表示一次 Agent 轮次。
	observationTypeAgent = "agent"
	// observationTypeChain 表示一次 ReAct 步骤。
	observationTypeChain = "chain"
	// observationTypeGeneration 表示一次模型调用。
	observationTypeGeneration = "generation"
	// observationTypeTool 表示一次工具调用。
	observationTypeTool = "tool"
	// observationLevelError 是 Langfuse 错误级别。
	observationLevelError = "ERROR"
	// genAIOperationChat 是对话模型调用操作名称。
	genAIOperationChat = "chat"
	// genAIOperationExecuteTool 是工具执行操作名称。
	genAIOperationExecuteTool = "execute_tool"
	// defaultGenerationSpanName 是未指定名称时的模型调用 span 名称。
	defaultGenerationSpanName = "generation llm"
)

// rootTraceContextKey 是根 trace 元数据在 context 中的键类型。
type rootTraceContextKey struct{}

// traceStateContextKey 是当前轮次观测状态在 context 中的键类型。
type traceStateContextKey struct{}

// rootTrace 保存一个 Langfuse trace 的稳定根身份。
type rootTrace struct {
	// sessionID 是根 egent 会话标识。
	sessionID string
	// turnID 是根 egent 轮次标识。
	turnID string
	// turnSequence 是根轮次在会话内的序号。
	turnSequence uint64
	// agentType 是根 Agent 类型。
	agentType agentsession.AgentType
}

// traceState 保存当前 observation 所属的根 trace 和轮次信息。
type traceState struct {
	// root 是当前 trace 的根身份。
	root rootTrace
	// turn 是当前 Agent 轮次的元数据。
	turn agent.TurnContext
	// stepIndex 是当前 ReAct 步骤序号。
	stepIndex int
}

// tracingMiddleware 使用 OpenTelemetry 记录 Agent 调用层级。
type tracingMiddleware struct {
	// BaseMiddleware 提供未被覆盖的中间件空实现。
	agent.BaseMiddleware
	// tracer 是创建 Agent、Step、模型和工具 span 的 tracer。
	tracer trace.Tracer
	// captureContent 表示是否把提示词、输出和工具内容写入 span。
	captureContent bool
}

// firstTokenRecorder 线程安全地记录一次模型响应首次产生内容的时间。
type firstTokenRecorder struct {
	// mu 保护首次内容时间。
	mu sync.Mutex
	// at 是首次收到正文或推理增量的时间。
	at time.Time
}

// newMiddleware 创建 Langfuse 兼容的 Agent trace 中间件。
func newMiddleware(tracer trace.Tracer, captureContent bool) agent.Middleware {
	return &tracingMiddleware{
		tracer:         tracer,
		captureContent: captureContent,
	}
}

// WrapTurn 创建一次 Agent 轮次的根 observation。
func (m *tracingMiddleware) WrapTurn(next agent.TurnFunc) agent.TurnFunc {
	return func(
		ctx context.Context,
		turnContext *agent.TurnContext,
		input agentturn.TurnInput,
	) (agentturn.TurnResult, error) {
		parentRoot, hasParentRoot := rootTraceFromContext(ctx)
		root := parentRoot
		startOptions := []trace.SpanStartOption{
			trace.WithSpanKind(trace.SpanKindInternal),
		}
		// 子轮次属于独立会话，使用自己的 session/turn 作为 trace 根，
		// 否则子链路会混入父 trace 的 session 视图而无法单独查询。
		childTurn := strings.TrimSpace(turnContext.ParentTurnID) != ""
		if !hasParentRoot || childTurn {
			if childTurn {
				startOptions = append(startOptions, trace.WithNewRoot())
			}
			root = rootTrace{
				sessionID:    turnContext.SessionID,
				turnID:       turnContext.TurnID,
				turnSequence: turnContext.TurnSequence,
				agentType:    turnContext.AgentType,
			}
			ctx = context.WithValue(ctx, rootTraceContextKey{}, root)
		}
		state := traceState{
			root: root,
			turn: *turnContext,
		}
		ctx = context.WithValue(ctx, traceStateContextKey{}, state)

		attributes := m.baseAttributes(state, observationTypeAgent)
		attributes = append(
			attributes,
			attribute.String(
				attrGenAIAgentName,
				string(turnContext.AgentType),
			),
		)
		if childTurn {
			// 子 trace 用 metadata 记录父链路，便于在 Langfuse 里回溯。
			attributes = append(
				attributes,
				attribute.String(
					attrTraceMetadataPrefix+"egent_parent_turn_id",
					turnContext.ParentTurnID,
				),
			)
			if hasParentRoot {
				attributes = append(
					attributes,
					attribute.String(
						attrTraceMetadataPrefix+"egent_parent_session_id",
						parentRoot.sessionID,
					),
				)
			}
		}
		if m.captureContent {
			attributes = appendJSONAttribute(
				attributes,
				attrObservationInput,
				turnInputTraceView{
					Messages: newMessagesTraceView(input.Messages),
				},
			)
		}

		startOptions = append(startOptions, trace.WithAttributes(attributes...))
		ctx, span := m.tracer.Start(
			ctx,
			"agent "+nonEmpty(string(turnContext.AgentType), "unknown"),
			startOptions...,
		)
		defer span.End()

		result, err := next(ctx, turnContext, input)
		if err != nil {
			recordSpanError(span, err)
			return agentturn.TurnResult{}, err
		}
		if m.captureContent {
			span.SetAttributes(jsonAttribute(
				attrObservationOutput,
				turnResultTraceView{
					Message: newMessageTraceView(result.Message),
					Usage:   newUsageTraceView(result.Usage),
				},
			))
		}
		return result, nil
	}
}

// WrapStep 创建一次 ReAct 步骤的 chain observation。
func (m *tracingMiddleware) WrapStep(next agent.StepFunc) agent.StepFunc {
	return func(
		ctx context.Context,
		turnContext *agent.TurnContext,
		stepIndex int,
	) (agent.StepResult, error) {
		state, _ := traceStateFromContext(ctx)
		state.turn = *turnContext
		state.stepIndex = stepIndex
		ctx = context.WithValue(ctx, traceStateContextKey{}, state)

		attributes := m.baseAttributes(state, observationTypeChain)
		ctx, span := m.tracer.Start(
			ctx,
			"step "+strconv.Itoa(stepIndex),
			trace.WithSpanKind(trace.SpanKindInternal),
			trace.WithAttributes(attributes...),
		)
		defer span.End()

		result, err := next(ctx, turnContext, stepIndex)
		if err != nil {
			recordSpanError(span, err)
			return agent.StepResult{}, err
		}
		if m.captureContent {
			span.SetAttributes(jsonAttribute(
				attrObservationOutput,
				stepTraceView{Done: result.Done},
			))
		}
		return result, nil
	}
}

// WrapModel 创建一次模型调用的 generation observation。
func (m *tracingMiddleware) WrapModel(next agent.ModelFunc) agent.ModelFunc {
	return m.wrapModel(next, defaultGenerationSpanName)
}

// wrapModel 使用指定 span 名称创建一次模型调用的 generation observation。
func (m *tracingMiddleware) wrapModel(
	next agent.ModelFunc,
	spanName string,
) agent.ModelFunc {
	spanName = nonEmpty(spanName, defaultGenerationSpanName)
	return func(
		ctx context.Context,
		request agentmodel.LLMRequest,
		onDelta model.LLMStreamHandler,
	) (model.LLMResponse, error) {
		state, _ := traceStateFromContext(ctx)
		attributes := m.baseAttributes(state, observationTypeGeneration)
		attributes = append(
			attributes,
			attribute.String(attrGenAIOperationName, genAIOperationChat),
			attribute.String(attrGenAIRequestModel, request.Model),
			attribute.String(attrObservationModelName, request.Model),
		)
		if request.MaxTokens > 0 {
			attributes = append(
				attributes,
				attribute.Int(attrGenAIRequestMaxTokens, request.MaxTokens),
			)
		}
		ctx, span := m.tracer.Start(
			ctx,
			spanName,
			trace.WithSpanKind(trace.SpanKindClient),
			trace.WithAttributes(attributes...),
		)
		defer span.End()

		var recorder firstTokenRecorder
		wrappedDelta := func(delta agentmodel.LLMDelta) error {
			if delta.Text != "" || delta.Reasoning != "" {
				recorder.observe(time.Now())
			}
			if onDelta == nil {
				return nil
			}
			return onDelta(delta)
		}

		request.CaptureRawRequest = m.captureContent && span.IsRecording()
		response, err := next(ctx, request, wrappedDelta)
		// 失败的尝试也有独立的输入。未发出请求或模型不提供原文时回退到统一视图。
		if request.CaptureRawRequest {
			if json.Valid(response.RawRequest) {
				span.SetAttributes(attribute.String(attrObservationInput, string(response.RawRequest)))
			} else {
				span.SetAttributes(jsonAttribute(attrObservationInput, newRequestTraceView(request)))
			}
		}
		// 原生正文只在本次观测中使用，避免由循环或摘要器继续持有。
		response.RawRequest = nil
		if err != nil {
			recordSpanError(span, err)
			return model.LLMResponse{}, err
		}

		if firstTokenAt := recorder.value(); !firstTokenAt.IsZero() {
			span.SetAttributes(attribute.String(
				attrObservationCompletionStartTime,
				firstTokenAt.UTC().Format(time.RFC3339Nano),
			))
		}
		span.SetAttributes(
			attribute.Int(
				attrGenAIUsageInputTokens,
				response.Usage.InputTokens,
			),
			attribute.Int(
				attrGenAIUsageOutputTokens,
				response.Usage.OutputTokens,
			),
		)
		if response.ID != "" {
			span.SetAttributes(observationMetadataAttribute(
				"response_id",
				response.ID,
			))
		}
		if response.StopReason != "" {
			span.SetAttributes(observationMetadataAttribute(
				"stop_reason",
				string(response.StopReason),
			))
		}
		if response.Usage.TotalTokens > 0 {
			span.SetAttributes(observationMetadataAttribute(
				"total_tokens",
				strconv.Itoa(response.Usage.TotalTokens),
			))
		}
		if response.Usage.CachedInputTokens > 0 {
			span.SetAttributes(observationMetadataAttribute(
				"cached_input_tokens",
				strconv.Itoa(response.Usage.CachedInputTokens),
			))
		}
		if m.captureContent {
			span.SetAttributes(jsonAttribute(
				attrObservationOutput,
				newResponseTraceView(response),
			))
		}
		return response, nil
	}
}

// WrapTool 创建一次工具调用的 tool observation。
func (m *tracingMiddleware) WrapTool(next agent.ToolFunc) agent.ToolFunc {
	return func(
		ctx context.Context,
		call convmessage.ToolCallPart,
	) agenttool.ToolResult {
		state, _ := traceStateFromContext(ctx)
		attributes := m.baseAttributes(state, observationTypeTool)
		attributes = append(
			attributes,
			attribute.String(attrGenAIOperationName, genAIOperationExecuteTool),
			attribute.String(attrGenAIToolName, call.Name),
			attribute.String(attrGenAIToolCallID, call.CallID),
			observationMetadataAttribute("tool_name", call.Name),
			observationMetadataAttribute("tool_call_id", call.CallID),
		)
		if m.captureContent {
			attributes = appendJSONAttribute(
				attributes,
				attrObservationInput,
				toolInputTraceView{
					CallID:    call.CallID,
					Name:      call.Name,
					Arguments: rawJSONValue(call.Arguments),
				},
			)
		}

		ctx, span := m.tracer.Start(
			ctx,
			"tool "+nonEmpty(call.Name, "unknown"),
			trace.WithSpanKind(trace.SpanKindInternal),
			trace.WithAttributes(attributes...),
		)
		defer span.End()

		result := next(ctx, call)
		if result.IsError {
			span.SetStatus(codes.Error, "tool returned an error")
			span.SetAttributes(
				attribute.String(attrObservationLevel, observationLevelError),
				attribute.String(
					attrObservationStatusMessage,
					"tool returned an error",
				),
			)
		}
		if m.captureContent {
			span.SetAttributes(jsonAttribute(
				attrObservationOutput,
				toolResultTraceView{
					Content: result.Content,
					IsError: result.IsError,
				},
			))
		}
		return result
	}
}

// baseAttributes 返回所有 observation 共有的 trace 和轮次属性。
func (m *tracingMiddleware) baseAttributes(
	state traceState,
	observationType string,
) []attribute.KeyValue {
	attributes := []attribute.KeyValue{
		attribute.String(attrObservationType, observationType),
	}
	root := state.root
	attributes = appendNonEmptyAttribute(
		attributes,
		attrLangfuseSessionID,
		root.sessionID,
	)
	attributes = appendNonEmptyAttribute(attributes, attrSessionID, root.sessionID)
	attributes = appendNonEmptyAttribute(
		attributes,
		attrGenAIConversationID,
		root.sessionID,
	)
	if root.sessionID != "" || root.turnID != "" {
		attributes = append(
			attributes,
			attribute.String(attrTraceName, traceName(root)),
		)
	}
	attributes = appendNonEmptyAttribute(
		attributes,
		attrTraceMetadataPrefix+"egent_root_session_id",
		root.sessionID,
	)
	attributes = appendNonEmptyAttribute(
		attributes,
		attrTraceMetadataPrefix+"egent_root_turn_id",
		root.turnID,
	)
	if root.turnSequence > 0 {
		attributes = append(
			attributes,
			attribute.String(
				attrTraceMetadataPrefix+"egent_root_turn_sequence",
				strconv.FormatUint(root.turnSequence, 10),
			),
		)
	}
	attributes = appendNonEmptyAttribute(
		attributes,
		attrTraceMetadataPrefix+"egent_root_agent_type",
		string(root.agentType),
	)

	attributes = appendNonEmptyAttribute(
		attributes,
		attrObservationMetadataPrefix+"egent_session_id",
		state.turn.SessionID,
	)
	attributes = appendNonEmptyAttribute(
		attributes,
		attrObservationMetadataPrefix+"egent_turn_id",
		state.turn.TurnID,
	)
	if state.turn.TurnSequence > 0 {
		attributes = append(
			attributes,
			attribute.String(
				attrObservationMetadataPrefix+"egent_turn_sequence",
				strconv.FormatUint(state.turn.TurnSequence, 10),
			),
		)
	}
	attributes = appendNonEmptyAttribute(
		attributes,
		attrObservationMetadataPrefix+"egent_agent_type",
		string(state.turn.AgentType),
	)
	attributes = appendNonEmptyAttribute(
		attributes,
		attrObservationMetadataPrefix+"egent_parent_turn_id",
		state.turn.ParentTurnID,
	)
	if state.stepIndex > 0 {
		attributes = append(
			attributes,
			attribute.String(
				attrObservationMetadataPrefix+"egent_step_index",
				strconv.Itoa(state.stepIndex),
			),
		)
	}
	return attributes
}

// rootTraceFromContext 读取当前 trace 的根身份。
func rootTraceFromContext(ctx context.Context) (rootTrace, bool) {
	if ctx == nil {
		return rootTrace{}, false
	}
	root, ok := ctx.Value(rootTraceContextKey{}).(rootTrace)
	return root, ok
}

// traceStateFromContext 读取当前 Agent observation 状态。
func traceStateFromContext(ctx context.Context) (traceState, bool) {
	if ctx == nil {
		return traceState{}, false
	}
	state, ok := ctx.Value(traceStateContextKey{}).(traceState)
	return state, ok
}

// observe 记录首次非空模型增量的时间。
func (r *firstTokenRecorder) observe(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at.IsZero() {
		r.at = at
	}
}

// value 返回首次非空模型增量的时间。
func (r *firstTokenRecorder) value() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.at
}

// traceName 返回可读且低基数的 Langfuse trace 名称。
func traceName(root rootTrace) string {
	if root.turnSequence > 0 {
		return "turn " + strconv.FormatUint(root.turnSequence, 10)
	}
	return "turn"
}

// appendJSONAttribute 把值编码为 JSON 字符串后追加到属性列表。
func appendJSONAttribute(
	attributes []attribute.KeyValue,
	key string,
	value any,
) []attribute.KeyValue {
	return append(attributes, jsonAttribute(key, value))
}

// jsonAttribute 把值编码为 JSON 字符串属性。
func jsonAttribute(key string, value any) attribute.KeyValue {
	encoded, err := json.Marshal(value)
	if err != nil {
		fallback, _ := json.Marshal(map[string]string{
			"serialization_error": err.Error(),
		})
		encoded = fallback
	}
	return attribute.String(key, string(encoded))
}

// observationMetadataAttribute 构造 observation metadata 属性。
func observationMetadataAttribute(key, value string) attribute.KeyValue {
	return attribute.String(attrObservationMetadataPrefix+key, value)
}

// appendNonEmptyAttribute 仅在值非空时追加字符串属性。
func appendNonEmptyAttribute(
	attributes []attribute.KeyValue,
	key string,
	value string,
) []attribute.KeyValue {
	if strings.TrimSpace(value) == "" {
		return attributes
	}
	return append(attributes, attribute.String(key, value))
}

// recordSpanError 把错误写入 OTel 和 Langfuse observation 状态。
func recordSpanError(span trace.Span, err error) {
	if err == nil {
		return
	}
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
	span.SetAttributes(
		attribute.String(attrObservationLevel, observationLevelError),
		attribute.String(attrObservationStatusMessage, err.Error()),
	)
}

// nonEmpty 返回去除首尾空白后的值，空值时使用回退值。
func nonEmpty(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

// 编译期检查 tracingMiddleware 实现完整 Agent 中间件接口。
var _ agent.Middleware = (*tracingMiddleware)(nil)
