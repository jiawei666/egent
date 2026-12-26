package turns

import (
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// StartTurnRequest 请求内核执行一个 Agent 轮次。
type StartTurnRequest struct {
	// SessionID 是轮次所属会话标识。
	SessionID string
	// Input 中的 Messages 只包含本轮新增输入；内核会在调用 Agent 前把
	// 它与会话历史合并。
	Input agentturn.TurnInput
	// ParentTurnID 关联父轮次；子轮次可以使用独立 SessionID。
	ParentTurnID string
	// Trigger 是触发原因，默认按普通输入处理。
	Trigger agentturn.TurnTrigger
	// RequestID 是客户端为同一意图生成的重试凭据；空值表示不参与去重。
	// 同键同参重试返回原轮次且不再启动执行，异参返回冲突。
	RequestID string
}

// InterjectRequest 描述向轮次收件箱注入的输入。
//
// 下一步输入由 Agent 在下一次模型调用前消费；下一轮输入在当前轮次结束后
// 作为后续轮次启动。
type InterjectRequest struct {
	// TurnID 是接收输入的目标轮次标识。
	TurnID string
	// Input 是包含待注入消息的输入。
	Input agentturn.TurnInput
	// Target 为空时默认使用下一步边界。
	Target agentturn.InboxTarget
}
