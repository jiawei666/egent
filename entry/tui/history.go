package tui

import (
	"fmt"
	"strings"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// restoreHistory 根据持久化消息重建当前会话的 transcript。
func (m *model) restoreHistory(messages []*egentv2.Message) {
	m.blocks = nil
	m.pendingSteers = nil
	m.blockIndex = make(map[string]*block)
	m.nextBlockID = 0
	m.lastTurnID = ""
	// 选择锚定在旧内容的行号上，内容整体重建后必须丢弃，否则会高亮错行。
	m.selection = textSelection{}

	calls := make(map[string]*egentv2.ToolCall)
	callTurns := make(map[string]string)
	for _, message := range messages {
		turnID := historyTurnID(message)
		if turnID != "" {
			m.lastTurnID = turnID
		}
		switch message.GetRole() {
		case egentv2.Role_ROLE_USER:
			m.restoreUserMessage(message)
		case egentv2.Role_ROLE_ASSISTANT:
			m.restoreAssistantMessage(turnID, message, calls, callTurns)
		case egentv2.Role_ROLE_TOOL:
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
// 消息正文是内核生成的 <goal_turn> 文本，直接铺开会把原始标记推到
// 屏幕上；这里只取轮次号和目标，步骤进度交给底部目标条。
func goalTurnNotice(message *egentv2.Message) (string, bool) {
	if message.GetSource().GetKind() != egentv2.SourceKind_SOURCE_KIND_GOAL {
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
func (m *model) restoreUserMessage(message *egentv2.Message) {
	if notice, ok := goalTurnNotice(message); ok {
		m.addNotice(notice, "history:goal:"+message.GetId())
		return
	}
	switch message.GetSource().GetKind() {
	case egentv2.SourceKind_SOURCE_KIND_SKILL:
		name := message.GetSource().GetSkillName()
		if name == "" {
			name = textSkillInjectedUnknown
		}
		m.addNotice(
			fmt.Sprintf(textSkillInjected, name),
			"history:skill:"+message.GetId(),
		)
		return
	case egentv2.SourceKind_SOURCE_KIND_COMPACTION:
		m.addNotice(
			textContextCompacted,
			"history:compaction:"+message.GetId(),
		)
		return
	}
	text := messageText(message)
	display := userInputDisplay(
		text,
		imagePartCount(message.GetParts()),
		documentPartCount(message.GetParts()),
	)
	if strings.TrimSpace(display) == "" {
		return
	}
	meta := ""
	switch message.GetSource().GetKind() {
	case egentv2.SourceKind_SOURCE_KIND_SUBAGENT:
		meta = "subagent"
	case egentv2.SourceKind_SOURCE_KIND_AGENT:
		meta = "agent"
	}
	m.addUserBlock(display, meta)
}

// addInjectedMessage 把子 Agent 或 Agent 注入的消息显示为提示块。
//
// 直接用户输入已经在提交时显示，这里只处理运行中才送达的非用户来源消息。
func (m *model) addInjectedMessage(message *egentv2.Message) {
	if notice, ok := goalTurnNotice(message); ok {
		m.addNotice(notice, "goal:turn:"+message.GetId())
		return
	}
	kind := message.GetSource().GetKind()
	switch kind {
	case egentv2.SourceKind_SOURCE_KIND_SUBAGENT, egentv2.SourceKind_SOURCE_KIND_AGENT:
	default:
		return
	}
	display := userInputDisplay(
		messageText(message),
		imagePartCount(message.GetParts()),
		documentPartCount(message.GetParts()),
	)
	if strings.TrimSpace(display) == "" {
		return
	}
	m.addUserBlock(display, sourceKindLabel(kind))
}

// sourceKindLabel 返回注入消息来源的展示标签，与协议枚举对应。
func sourceKindLabel(kind egentv2.SourceKind) string {
	switch kind {
	case egentv2.SourceKind_SOURCE_KIND_SUBAGENT:
		return "subagent"
	case egentv2.SourceKind_SOURCE_KIND_AGENT:
		return "agent"
	default:
		return ""
	}
}

// restoreAssistantMessage 恢复助手正文、工具调用和计划更新调用。
func (m *model) restoreAssistantMessage(
	turnID string,
	message *egentv2.Message,
	calls map[string]*egentv2.ToolCall,
	callTurns map[string]string,
) {
	stepIndex := int(message.GetStepSequence())
	if text := messageText(message); strings.TrimSpace(text) != "" {
		m.addBlock(&block{
			key:       fmt.Sprintf("assistant:%s:%d", turnID, stepIndex),
			kind:      blockAssistant,
			text:      text,
			turnID:    turnID,
			stepIndex: stepIndex,
			revision:  1,
		})
	}

	createdAt := timeValue(message.GetCreatedAt())
	for _, part := range message.GetParts() {
		call := part.GetToolCall()
		if call == nil {
			continue
		}
		calls[call.GetCallId()] = call
		callTurns[call.GetCallId()] = turnID
		toolBlock := m.ensureToolBlock(turnID, call)
		toolBlock.startedAt = createdAt
		toolBlock.revision++
	}
}

// restoreToolMessage 把持久化工具结果关联回对应的工具显示块。
func (m *model) restoreToolMessage(
	turnID string,
	message *egentv2.Message,
	calls map[string]*egentv2.ToolCall,
	callTurns map[string]string,
) {
	createdAt := timeValue(message.GetCreatedAt())
	for _, part := range message.GetParts() {
		result := part.GetToolResult()
		if result == nil {
			continue
		}
		call, exists := calls[result.GetCallId()]
		if !exists {
			continue
		}
		callTurnID := callTurns[result.GetCallId()]
		if callTurnID == "" {
			callTurnID = turnID
		}
		toolResult := &egentv2.ToolResult{
			CallId:  result.GetCallId(),
			Content: result.GetContent(),
			IsError: result.GetIsError(),
		}
		toolBlock := m.ensureToolBlock(callTurnID, call)
		toolBlock.running = false
		toolBlock.finishedAt = createdAt
		toolBlock.toolResult = toolResult
		toolBlock.revision++
	}
}

// historyTurnID 返回历史消息用于显示块分组的稳定轮次标识。
func historyTurnID(message *egentv2.Message) string {
	if turnID := strings.TrimSpace(message.GetTurnId()); turnID != "" {
		return turnID
	}
	if sequence := message.GetTurnSequence(); sequence > 0 {
		return fmt.Sprintf("history-turn-%d", sequence)
	}
	return fmt.Sprintf("history-message-%d", message.GetSequence())
}
