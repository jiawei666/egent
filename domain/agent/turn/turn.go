// Package turn 维护轮次聚合：轮次接受、收件箱、清单、终态与事件。
package turn

import (
	"time"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// TurnTrigger 表示一次轮次由什么触发。
//
// 它记录的是“谁要求开始这一轮”，与执行中使用哪个 Agent 无关：同一会话的
// 普通输入、目标自动续行和父 Agent 委派都要能区分开。
type TurnTrigger string

const (
	// TurnTriggerInput 表示这一轮由宿主提交的输入触发。
	TurnTriggerInput TurnTrigger = "input"
	// TurnTriggerGoal 表示这一轮由目标自动续行触发。
	TurnTriggerGoal TurnTrigger = "goal"
	// TurnTriggerDelegated 表示这一轮由父 Agent 委派子会话触发。
	TurnTriggerDelegated TurnTrigger = "delegated"
)

// TurnRecord 是一条已接受的轮次事实。
//
// 它记录“谁在什么时候因为什么开始了一轮、最后怎么结束”，供恢复、中断识别和
// 客户端展示使用；具体的模型与工具过程不在这里。
type TurnRecord struct {
	// ID 是轮次标识。
	ID string
	// SessionID 是轮次所属会话。
	SessionID string
	// TurnSequence 是会话内轮次序号。
	TurnSequence uint64
	// ParentTurnID 是委派或续行的父轮次。
	ParentTurnID string
	// agentsession.AgentType 是执行本轮次的 Agent 类型。
	AgentType agentsession.AgentType
	// Trigger 是触发原因。
	Trigger TurnTrigger
	// Status 是轮次状态。
	Status TurnStatus
	// GoalTurn 是目标续行序号；普通轮次为 0。
	GoalTurn int
	// Owner 是接受轮次的进程实例标识。
	Owner string
	// FailureReason 是失败或中断原因。
	FailureReason string
	// FinalMessageID 是成功轮次的最终助手消息标识。
	FinalMessageID string
	// Usage 是本轮累计 token 用量。
	Usage modelcontext.LLMUsage
	// Model 是本轮使用的主模型标识。
	Model string
	// StartedAt 是接受时间。
	StartedAt time.Time
	// FinishedAt 是终态时间；运行中为空。
	FinishedAt *time.Time
}

// TurnResult 是一次 Agent 轮次成功结束时的输出。
type TurnResult struct {
	// Message 是最终助手消息。
	Message convmessage.Message
	// Usage 是本轮所有模型请求累计的 token 用量。
	Usage modelcontext.LLMUsage
	// Model 是本轮使用的主模型标识，供终态展示与成本归因。
	Model string
	// ContextAnchor 是本轮最后一次真实请求对应的新锚；为空表示本轮没有可用锚
	// （例如发生过压缩，可见历史已经改变）。
	ContextAnchor *modelcontext.ContextAnchor
}

// TurnStatus 表示一次轮次的生命周期状态。
//
// 运行中的轮次与落库的轮次记录共用同一套取值：两个入口描述的是同一个概念，
// 不另造第二套枚举。接受但尚未开始用 accepted，进程重启后确认无法恢复用
// interrupted。
type TurnStatus string

const (
	// TurnStatusAccepted 表示轮次已被接受、尚未开始运行。
	TurnStatusAccepted TurnStatus = "accepted"
	// TurnStatusRunning 表示轮次正在运行。
	TurnStatusRunning TurnStatus = "running"
	// TurnStatusCompleted 表示轮次正常结束。
	TurnStatusCompleted TurnStatus = "completed"
	// TurnStatusFailed 表示轮次因错误结束。
	TurnStatusFailed TurnStatus = "failed"
	// TurnStatusCanceled 表示轮次被取消。
	TurnStatusCanceled TurnStatus = "canceled"
	// TurnStatusInterrupted 表示进程中断后确认无法恢复的轮次。
	TurnStatusInterrupted TurnStatus = "interrupted"
)

// TurnInfo 是 Runtime 持有的一次轮次身份及父级元数据。
type TurnInfo struct {
	// TurnID 是轮次的唯一标识。
	TurnID string
	// TurnSequence 是轮次在会话内单调递增的序号。
	TurnSequence uint64
	// ParentTurnID 是父轮次标识，没有父轮次时为空。
	ParentTurnID string
	// SessionID 是轮次所属会话标识。
	SessionID string
	// agentsession.AgentType 是执行该轮次的 Agent 类型。
	AgentType agentsession.AgentType
}

// TurnOutcome 是 Runtime 轮次的终态结果。
type TurnOutcome struct {
	// Info 是轮次身份信息。
	Info TurnInfo
	// Status 是轮次终态。
	Status TurnStatus
	// Result 是成功轮次的输出。
	Result *TurnResult
	// Err 是失败或取消原因。
	Err error
	// StartedAt 是轮次开始时间。
	StartedAt time.Time
	// FinishedAt 是轮次结束时间。
	FinishedAt time.Time
}
