package modelcontext

import (
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"time"
)

// ContextCompaction 记录一次上下文压缩：用模型生成的检查点替代旧消息范围。
//
// 原始消息仍保留在只追加的消息日志中。消费方以最新压缩的 SummaryMessage
// 构建当前模型视图，并同时应用所有压缩记录里的 ShadowedMessageIDs 并集。
type ContextCompaction struct {
	// ID 是压缩检查点的唯一标识。
	ID string
	// SessionID 是压缩所属会话的标识。
	SessionID string
	// TurnID 是触发压缩的轮次标识。
	TurnID string
	// TurnSequence 是触发压缩的轮次序号。
	TurnSequence uint64
	// Summary 是供展示和追踪使用的摘要文本。
	Summary string
	// SummaryMessage 是投影到模型上下文中的摘要消息。
	SummaryMessage convmessage.Message
	// ShadowedMessages 保存被此检查点遮蔽的消息快照。
	ShadowedMessages []convmessage.Message
	// ShadowedMessageIDs 保存被遮蔽消息的 ID，用于派生当前可见上下文。
	ShadowedMessageIDs []string
	// StartSequence 是原始消息范围中首个被遮蔽消息的序号。
	StartSequence int64
	// EndSequence 是原始消息范围中最后被遮蔽消息的序号。
	EndSequence int64
	// BeforeTokens 是压缩前的估算 token 数。
	BeforeTokens int
	// AfterTokens 是压缩后的估算 token 数。
	AfterTokens int
	// Model 是生成摘要所用模型的标识。
	Model string
	// Usage 是生成摘要时的模型用量。
	Usage LLMUsage
	// CreatedAt 是检查点创建时间。
	CreatedAt time.Time
}
