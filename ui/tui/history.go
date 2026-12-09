package tui

import (
	"fmt"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// restoreHistory 根据持久化消息重建当前会话的 transcript。
func (m *model) restoreHistory(messages []domain.Message) {
	m.blocks = nil
	m.pendingSteers = nil
	m.blockIndex = make(map[string]*block)
	m.nextBlockID = 0
	m.lastTurnID = ""
	// 选择锚定在旧内容的行号上，内容整体重建后必须丢弃，否则会高亮错行。
	m.selection = textSelection{}

	calls := make(map[string]domain.ToolCallPart)
	callTurns := make(map[string]string)
	for _, message := range messages {
		turnID := historyTurnID(message)
		if turnID != "" {
			m.lastTurnID = turnID
		}
		switch message.Role {
		case domain.RoleUser:
			m.restoreUserMessage(message)
		case domain.RoleAssistant:
			m.restoreAssistantMessage(turnID, message, calls, callTurns)
		case domain.RoleTool:
			m.restoreToolMessage(turnID, message, calls, callTurns)
		}
	}

	for _, current := range m.blocks {
		if current.kind == blockTool && current.toolResult == nil {
			current.running = false
		}
	}
	// 恢复的历史可能远超展示上限，先裁到窗口大小再渲染首帧。
	m.trimBlocks()
}

// goalTurnNotice 把 goal 轮次消息压成一行提示。
//
// 消息正文是 Runtime 生成的 <goal_turn> 文本，直接铺开会把原始标记推到
// 屏幕上；这里只取轮次号和目标，步骤进度交给底部目标条。
func goalTurnNotice(message domain.Message) (string, bool) {
	if message.Source.Kind != domain.MessageSourceGoal {
		return "", false
	}
	var objective, turn string
	for _, line := range strings.Split(messageText(message), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "Objective: "); ok && objective == "" {
			objective = oneLine(rest)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "Turn: "); ok && turn == "" {
			turn = rest
		}
	}
	switch {
	case turn != "" && objective != "":
		return fmt.Sprintf(textGoalTurnInjected, turn, objective), true
	case objective != "":
		return fmt.Sprintf(textGoalTurnObjective, objective), true
	default:
		return textGoalTurnPlain, true
	}
}

// restoreUserMessage 把历史用户消息、技能注入或压缩摘要恢复为对应显示块。
func (m *model) restoreUserMessage(message domain.Message) {
	if notice, ok := goalTurnNotice(message); ok {
		m.addNotice(notice, "history:goal:"+message.ID)
		return
	}
	if message.Source.Kind == domain.MessageSourceSkill {
		name := message.Source.SkillName
		if name == "" {
			name = textSkillInjectedUnknown
		}
		m.addNotice(
			fmt.Sprintf(textSkillInjected, name),
			"history:skill:"+message.ID,
		)
		return
	}
	if message.Source.Kind == domain.MessageSourceCompaction {
		m.addNotice(
			textContextCompacted,
			"history:compaction:"+message.ID,
		)
		return
	}
	text := messageText(message)
	display := userInputDisplay(
		text,
		imagePartCount(message.Parts),
		documentPartCount(message.Parts),
	)
	if strings.TrimSpace(display) == "" {
		return
	}
	meta := ""
	switch message.Source.Kind {
	case domain.MessageSourceSubagent:
		meta = "subagent"
	case domain.MessageSourceAgent:
		meta = "agent"
	}
	m.addUserBlock(display, meta)
}

// addInjectedMessage 把子 Agent 或 Agent 注入的消息显示为提示块。
//
// 直接用户输入已经在提交时显示，这里只处理运行中才送达的非用户来源消息。
func (m *model) addInjectedMessage(message domain.Message) {
	if notice, ok := goalTurnNotice(message); ok {
		m.addNotice(notice, "goal:turn:"+message.ID)
		return
	}
	switch message.Source.Kind {
	case domain.MessageSourceSubagent, domain.MessageSourceAgent:
	default:
		return
	}
	display := userInputDisplay(
		messageText(message),
		imagePartCount(message.Parts),
		documentPartCount(message.Parts),
	)
	if strings.TrimSpace(display) == "" {
		return
	}
	m.addUserBlock(display, string(message.Source.Kind))
}

// restoreAssistantMessage 恢复助手正文、工具调用和计划更新调用。
func (m *model) restoreAssistantMessage(
	turnID string,
	message domain.Message,
	calls map[string]domain.ToolCallPart,
	callTurns map[string]string,
) {
	if text := messageText(message); strings.TrimSpace(text) != "" {
		m.addBlock(&block{
			key:       fmt.Sprintf("assistant:%s:%d", turnID, message.StepSeq),
			kind:      blockAssistant,
			text:      text,
			turnID:    turnID,
			stepIndex: message.StepSeq,
			revision:  1,
		})
	}

	for _, part := range message.Parts {
		call, ok := toolCallPart(part)
		if !ok {
			continue
		}
		calls[call.CallID] = call
		callTurns[call.CallID] = turnID
		toolBlock := m.ensureToolBlock(turnID, call)
		toolBlock.startedAt = message.CreatedAt
		toolBlock.revision++
	}
}

// restoreToolMessage 把持久化工具结果关联回对应的工具显示块。
func (m *model) restoreToolMessage(
	turnID string,
	message domain.Message,
	calls map[string]domain.ToolCallPart,
	callTurns map[string]string,
) {
	for _, part := range message.Parts {
		result, ok := toolResultPart(part)
		if !ok {
			continue
		}
		call, exists := calls[result.CallID]
		if !exists {
			continue
		}
		callTurnID := callTurns[result.CallID]
		if callTurnID == "" {
			callTurnID = turnID
		}
		toolResult := domain.ToolResult{
			Content: result.Content,
			IsError: result.IsError,
		}
		toolBlock := m.ensureToolBlock(callTurnID, call)
		toolBlock.running = false
		toolBlock.finishedAt = message.CreatedAt
		toolBlock.toolResult = &toolResult
		toolBlock.revision++
	}
}

// toolCallPart 提取消息中的工具调用分段。
func toolCallPart(part domain.ContentPart) (domain.ToolCallPart, bool) {
	switch value := part.(type) {
	case domain.ToolCallPart:
		return value, true
	case *domain.ToolCallPart:
		if value != nil {
			return *value, true
		}
	}
	return domain.ToolCallPart{}, false
}

// toolResultPart 提取消息中的工具结果分段。
func toolResultPart(part domain.ContentPart) (domain.ToolResultPart, bool) {
	switch value := part.(type) {
	case domain.ToolResultPart:
		return value, true
	case *domain.ToolResultPart:
		if value != nil {
			return *value, true
		}
	}
	return domain.ToolResultPart{}, false
}

// historyTurnID 返回历史消息用于显示块分组的稳定轮次标识。
func historyTurnID(message domain.Message) string {
	if turnID := strings.TrimSpace(message.TurnID); turnID != "" {
		return turnID
	}
	if message.TurnSequence > 0 {
		return fmt.Sprintf("history-turn-%d", message.TurnSequence)
	}
	return fmt.Sprintf("history-message-%d", message.Sequence)
}

// imagePartCount 统计消息中的图片分段数量。
func imagePartCount(parts []domain.ContentPart) int {
	count := 0
	for _, part := range parts {
		switch value := part.(type) {
		case domain.ImagePart:
			count++
		case *domain.ImagePart:
			if value != nil {
				count++
			}
		}
	}
	return count
}

// documentPartCount 统计消息中的文档分段数量。
func documentPartCount(parts []domain.ContentPart) int {
	count := 0
	for _, part := range parts {
		switch value := part.(type) {
		case domain.DocumentPart:
			count++
		case *domain.DocumentPart:
			if value != nil {
				count++
			}
		}
	}
	return count
}
