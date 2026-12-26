package history

import (
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	modelcontext "github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// VisibleMessages 从只追加消息日志派生当前模型可见的消息，不会删除原始消息。
//
// 投影只采用最新压缩摘要，但所有历史检查点都共同提供遮蔽范围：一次压缩遮蔽
// 过的消息即使后来的检查点重新划定范围，也不能重新出现在模型视图里。
func VisibleMessages(
	messages []convmessage.Message,
	compactions []modelcontext.ContextCompaction,
) []convmessage.Message {
	if len(compactions) == 0 {
		return messages
	}

	shadowed := make(map[string]struct{})
	for _, compaction := range compactions {
		for _, id := range compaction.ShadowedMessageIDs {
			shadowed[id] = struct{}{}
		}
	}

	latest, ok := latestCompaction(compactions)
	if !ok {
		surface := make([]convmessage.Message, 0, len(messages))
		for _, message := range messages {
			if _, hidden := shadowed[message.ID]; hidden {
				continue
			}
			surface = append(surface, message)
		}
		return surface
	}

	surface := make([]convmessage.Message, 0, len(messages)+1)
	index := 0
	for index < len(messages) && messages[index].Sequence < latest.StartSequence {
		message := messages[index]
		index++
		if _, hidden := shadowed[message.ID]; hidden {
			continue
		}
		surface = append(surface, message)
	}
	surface = append(surface, latest.SummaryMessage)
	for index < len(messages) && messages[index].Sequence <= latest.EndSequence {
		index++
	}
	for ; index < len(messages); index++ {
		message := messages[index]
		if _, hidden := shadowed[message.ID]; hidden {
			continue
		}
		surface = append(surface, message)
	}
	return surface
}

// latestCompaction 返回创建时间最新的压缩检查点；时间相同时取列表中靠后者。
func latestCompaction(compactions []modelcontext.ContextCompaction) (modelcontext.ContextCompaction, bool) {
	if len(compactions) == 0 {
		return modelcontext.ContextCompaction{}, false
	}
	latest := compactions[0]
	for _, candidate := range compactions[1:] {
		if candidate.CreatedAt.Before(latest.CreatedAt) {
			continue
		}
		latest = candidate
	}
	return latest, true
}
