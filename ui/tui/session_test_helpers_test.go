package tui

import (
	"context"
	"fmt"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// tuiTestAgent 是只用于创建会话绑定的测试 Agent。
type tuiTestAgent struct{}

// Description 返回测试 Agent 描述。
func (tuiTestAgent) Description() string {
	return "tui test agent"
}

// Turn 拒绝执行；这些测试不会启动真实轮次。
func (tuiTestAgent) Turn(
	context.Context,
	domain.TurnInput,
) (*agent.EventStream, error) {
	return nil, fmt.Errorf("tui test agent turn should not be called")
}

// Compact 返回空检查点；这些测试不会触发真实压缩。
func (tuiTestAgent) Compact(
	context.Context,
	string,
	[]domain.Message,
) (*domain.ContextCompaction, error) {
	return nil, nil
}

// newTUITestManager 创建已注册主 Agent 的 Runtime。
func newTUITestManager(t *testing.T) *runtime.Manager {
	t.Helper()
	manager := runtime.NewManager()
	if err := manager.RegisterAgent(runtime.AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: tuiTestAgent{},
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	return manager
}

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
