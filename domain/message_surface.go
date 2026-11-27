package domain

// BuildVisibleMessages 从只追加消息日志派生当前模型可见的消息，不会删除原始
// 消息。投影时只采用最新压缩摘要，但所有历史压缩记录仍共同提供遮蔽范围。
func BuildVisibleMessages(
	messages []Message,
	compactions []ContextCompaction,
) []Message {
	if len(compactions) == 0 {
		return messages
	}

	shadowedIDs := make(map[string]struct{})
	for _, compaction := range compactions {
		for _, id := range compaction.ShadowedMessageIDs {
			shadowedIDs[id] = struct{}{}
		}
	}

	latest, ok := latestCompaction(compactions)
	if !ok {
		surface := make([]Message, 0, len(messages))
		for _, message := range messages {
			if _, shadowed := shadowedIDs[message.ID]; shadowed {
				continue
			}
			surface = append(surface, message)
		}
		return surface
	}

	surface := make([]Message, 0, len(messages)+1)
	messageIndex := 0
	for messageIndex < len(messages) &&
		messages[messageIndex].Sequence < latest.StartSequence {
		message := messages[messageIndex]
		messageIndex++
		if _, shadowed := shadowedIDs[message.ID]; shadowed {
			continue
		}
		surface = append(surface, message)
	}
	surface = append(surface, latest.SummaryMessage)
	for messageIndex < len(messages) &&
		messages[messageIndex].Sequence <= latest.EndSequence {
		messageIndex++
	}
	for ; messageIndex < len(messages); messageIndex++ {
		message := messages[messageIndex]
		if _, shadowed := shadowedIDs[message.ID]; shadowed {
			continue
		}
		surface = append(surface, message)
	}
	return surface
}

// latestCompaction 返回创建时间最新的压缩检查点。
func latestCompaction(
	compactions []ContextCompaction,
) (ContextCompaction, bool) {
	if len(compactions) == 0 {
		return ContextCompaction{}, false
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
