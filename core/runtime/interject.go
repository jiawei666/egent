package runtime

import "github.com/jiawei666/egent/domain"

// InterjectRequest 描述向轮次收件箱注入的输入。
//
// 下一步输入由 Agent 在下一次模型调用前消费；下一轮输入在当前轮次结束后
// 作为后续轮次启动。
type InterjectRequest struct {
	// TurnID 是接收输入的目标轮次标识。
	TurnID string
	// Input 是包含待注入消息的输入。
	Input domain.TurnInput
	// Target 为空时默认使用下一步边界。
	Target domain.InboxTarget
}
