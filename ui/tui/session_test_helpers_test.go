package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// pressEnter 模拟按下 Enter 并让延迟提交到期，返回提交命令。
//
// Enter 现在不会立刻提交：终端可能正在分段写入一段粘贴，后面紧跟的文字说明
// 那个换行属于粘贴内容。测试里直接把到期消息送进来，等价于「没有后续输入」。
func pressEnter(current *model) tea.Cmd {
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next, ok := updated.(*model)
	if !ok || !next.submitPending {
		// Enter 被别的层消费了（斜杠菜单、帮助面板等），返回它自己的命令。
		return command
	}
	_, submit := next.Update(deferredSubmitMessage{seq: next.submitSeq})
	return submit
}
