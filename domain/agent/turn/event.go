package turn

import (
	"time"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// TurnEventType 标识 Agent 轮次事件的具体类型。
type TurnEventType string

const (
	// EventTurnStarted 表示轮次开始。
	EventTurnStarted TurnEventType = "turn_started"
	// EventStepStarted 表示一个模型步骤开始。
	EventStepStarted TurnEventType = "step_started"
	// EventInputInjected 表示投递到收件箱的输入已被 Agent 消费并写入消息日志。
	EventInputInjected TurnEventType = "input_injected"
	// EventModelDelta 表示模型产生了一段流式增量。
	EventModelDelta TurnEventType = "model_delta"
	// EventModelRetry 表示模型请求失败后即将重试。
	EventModelRetry TurnEventType = "model_retry"
	// EventModelCompleted 表示模型完成一次响应。
	EventModelCompleted TurnEventType = "model_completed"
	// EventToolStarted 表示工具开始执行。
	EventToolStarted TurnEventType = "tool_started"
	// EventToolCompleted 表示工具执行完成。
	EventToolCompleted TurnEventType = "tool_completed"
	// EventContextCompacted 表示上下文压缩成功。
	EventContextCompacted TurnEventType = "context_compacted"
	// EventContextCompactionFailed 表示上下文压缩失败。
	EventContextCompactionFailed TurnEventType = "context_compaction_failed"
	// EventStepCompleted 表示一个模型步骤成功结束。
	EventStepCompleted TurnEventType = "step_completed"
	// EventStepFailed 表示一个模型步骤失败。
	EventStepFailed TurnEventType = "step_failed"
	// EventTurnCompleted 表示整个轮次成功结束。
	EventTurnCompleted TurnEventType = "turn_completed"
	// EventTurnFailed 表示整个轮次失败。
	EventTurnFailed TurnEventType = "turn_failed"
)

// TurnEvent 是 Agent 轮次事件流中的一项。
type TurnEvent struct {
	// Type 是事件类型。
	Type TurnEventType
	// TurnID 是事件所属轮次标识。
	TurnID string
	// StepIndex 是轮次内从 1 开始的步骤序号，轮次级事件为零。
	StepIndex int
	// Sequence 是事件发布时的单调递增序号。
	Sequence uint64
	// OccurredAt 是事件创建时间。
	OccurredAt time.Time

	// Delta 是模型流式增量事件携带的数据。
	Delta *agentmodel.LLMDelta
	// Retry 是模型重试事件携带的数据。
	Retry *ModelRetry
	// Message 是消息相关事件携带的数据。
	Message *convmessage.Message
	// NewMessages 是轮次开始事件携带的本轮新增输入消息。
	NewMessages []convmessage.Message
	// ToolCall 是工具开始事件携带的调用信息。
	ToolCall *convmessage.ToolCallPart
	// agenttool.ToolResult 是工具完成事件携带的执行结果。
	ToolResult *agenttool.ToolResult
	// Usage 是模型完成事件携带的单次请求 token 用量。
	Usage *modelcontext.LLMUsage
	// Compaction 是上下文压缩事件携带的检查点。
	Compaction *modelcontext.ContextCompaction
	// Result 是轮次成功完成时携带的终态结果。
	Result *TurnResult
	// Err 是失败事件携带的错误。
	Err error
}

// ModelRetry 描述一次即将执行的模型请求重试。
type ModelRetry struct {
	// Attempt 是即将尝试的序号，首次失败后的重试从 2 开始。
	Attempt int
	// agentmodel.MaxAttempts 是单次模型请求允许的最大尝试次数。
	MaxAttempts int
	// Delay 是本次重试前的等待时间。
	Delay time.Duration
	// Err 是上一次尝试返回的错误。
	Err error
}

// SessionEvent 是投递给会话订阅者的一条轮次事件。
type SessionEvent struct {
	// SessionID 是事件所属会话的标识。
	SessionID string
	// DeliverySeq 是 Hub 为本次投递分配的单调递增序号。
	DeliverySeq uint64
	// Info 是产生事件的轮次身份信息。
	Info TurnInfo
	// Event 是 Agent 产生的原始轮次事件。
	Event TurnEvent
}
