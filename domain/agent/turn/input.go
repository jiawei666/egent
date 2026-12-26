package turn

import (
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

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
	// agentsession.AgentType 是执行当前轮次的 Agent 类型。
	AgentType agentsession.AgentType
	// WorkingDirectory 是当前会话的工作目录，工具按它在会话目录里读写文件。
	WorkingDirectory string
	// Messages 是本轮开始时模型可见的历史消息及最新输入。
	Messages []convmessage.Message
	// NewMessages 是本轮新增的输入消息，即已经写进消息日志、并包含在 Messages
	// 末尾的那几条。Runtime 启动轮次时填充；Agent 用它构造轮次开始事件，
	// 前端据此显示自己无法回显的输入。
	NewMessages []convmessage.Message
	// ContextAnchor 是会话上一次真实请求的用量锚，轮次内只对锚之后的新增消息估算。
	ContextAnchor modelcontext.ContextAnchor
	// GoalTurn 是当前轮次属于第几轮目标续行；0 表示普通轮次。
	GoalTurn int
	// Inbox 接收轮次执行期间注入的跨步骤消息。
	Inbox *MessageInbox
}

// HasDirectHumanInput 报告本轮新增输入里是否有直接人类消息。
//
// 只认来源为 user 的消息：目标续行、技能注入、子智能体报告、压缩摘要和 Agent
// 自己生成的提示即使采用 user 角色，也不代表有人在本轮做过决定。
func HasDirectHumanInput(messages []convmessage.Message) bool {
	for _, message := range messages {
		if message.Source.Kind == convmessage.MessageSourceUser {
			return true
		}
	}
	return false
}
