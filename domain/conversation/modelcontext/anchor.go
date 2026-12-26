package modelcontext

import (
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// ContextAnchor 记录一次真实模型请求已经覆盖到的历史位置和实际用量。
//
// 提供商在每次响应里返回真实输入 token 数，它比本地估算精确得多。把它连同
// 「这次请求覆盖到哪条消息」和「请求信封指纹」一起保存，下一次请求就只需要
// 估算锚之后新增的消息，误差不再随历史长度放大，进程重启也不必重新学倍率。
//
// 零值表示没有可用锚，调用方应退回全量估算。
type ContextAnchor struct {
	// Tokens 是提供商返回的真实输入 token 数，已包含系统指令、工具定义和历史。
	Tokens int
	// Sequence 是该请求覆盖到的最后一条消息的持久化序号。
	Sequence int64
	// Envelope 是请求信封指纹（模型、系统指令、工具集）；指纹不一致时锚失效。
	Envelope string
}

// Valid 报告锚是否可用。
func (a ContextAnchor) Valid() bool {
	return a.Tokens > 0 && a.Envelope != ""
}

// CoveredMessageCount 返回用量锚覆盖到的消息条数。
//
// 锚的 token 数是提供商返回的真实输入量，已经包含它覆盖的那段历史，因此这段
// 历史不再参与估算。只有已持久化（正序号）且不晚于锚位置的消息才算被覆盖：
// 尚未落库的消息没有可比较的序号，算进来会把它们的 token 当作免费额度。
func CoveredMessageCount(
	anchor ContextAnchor,
	messages []convmessage.Message,
	envelope string,
) (int, bool) {
	if !anchor.Valid() || anchor.Envelope != envelope {
		return 0, false
	}
	covered := 0
	for covered < len(messages) && messages[covered].Sequence > 0 &&
		messages[covered].Sequence <= anchor.Sequence {
		covered++
	}
	return covered, true
}

// AnchorCandidate 返回本次请求对应的新锚候选。
//
// 只记录覆盖位置和信封指纹；用量必须来自提供商返回的真实 usage，由调用方在
// 响应回来后填入。入参是投影后的请求消息：末尾没有持久化序号时无法定位增量，返回 nil。
func AnchorCandidate(messages []convmessage.Message, envelope string) *ContextAnchor {
	if len(messages) == 0 {
		return nil
	}
	last := messages[len(messages)-1].Sequence
	if last <= 0 {
		return nil
	}
	return &ContextAnchor{Sequence: last, Envelope: envelope}
}
