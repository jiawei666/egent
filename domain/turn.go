package domain

// TurnInput 是一次 Agent 轮次所需的对话状态和 Runtime 上下文。
type TurnInput struct {
	// TurnID 是当前轮次的唯一标识。
	TurnID string
	// SessionID 是当前会话标识。
	SessionID string
	// ParentTurnID 是父 Agent 轮次标识，没有父轮次时为空。
	ParentTurnID string
	// TurnSequence 是当前轮次在会话内单调递增的序号。
	TurnSequence uint64
	// AgentType 是执行当前轮次的 Agent 类型。
	AgentType AgentType
	// WorkingDirectory 是当前会话的工作目录，工具按它在会话目录里读写文件。
	WorkingDirectory string
	// Messages 是本轮开始时模型可见的历史消息及最新输入。
	Messages []Message
	// NewMessages 是本轮新增的输入消息，即已经写进消息日志、并包含在 Messages
	// 末尾的那几条。Runtime 启动轮次时填充；Agent 用它构造轮次开始事件，
	// 前端据此显示自己无法回显的输入。
	NewMessages []Message
	// ContextAnchor 是会话上一次真实请求的用量锚，轮次内只对锚之后的新增消息估算。
	ContextAnchor ContextAnchor
	// GoalTurn 是当前轮次属于第几轮目标续行；0 表示普通轮次。
	GoalTurn int
	// Inbox 接收轮次执行期间注入的跨步骤消息。
	Inbox *MessageInbox
}

// TurnResult 是一次 Agent 轮次成功结束时的输出。
type TurnResult struct {
	// Message 是最终助手消息。
	Message Message
	// Usage 是本轮所有模型请求累计的 token 用量。
	Usage LLMUsage
	// ContextAnchor 是本轮最后一次真实请求对应的新锚；为空表示本轮没有可用锚
	// （例如发生过压缩，可见历史已经改变）。
	ContextAnchor *ContextAnchor
}
