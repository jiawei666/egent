package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/domain"
)

// ctrlC 构造一次 ctrl+c 按键。
func ctrlC() tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyCtrlC}
}

// quits 判断按键命令是否要求结束进程。
func quits(command tea.Cmd) bool {
	if command == nil {
		return false
	}
	_, ok := command().(tea.QuitMsg)
	return ok
}

// TestCtrlCDiscardsDraftBeforeQuit 验证有草稿时 ctrl+c 只清空输入框。
func TestCtrlCDiscardsDraftBeforeQuit(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("一半的请求")
	current.running = true

	command, handled := current.handleKey(ctrlC())
	if !handled {
		t.Fatal("ctrl+c 未被处理")
	}
	if quits(command) {
		t.Fatal("有草稿时 ctrl+c 不应结束进程")
	}
	if value := current.composer.Value(); value != "" {
		t.Fatalf("composer = %q, 期望清空", value)
	}
	if !current.running {
		t.Fatal("清空草稿不应该中止正在运行的轮次")
	}
}

// TestCtrlCDiscardsAttachedImages 验证清空草稿同时丢弃已附加的图片。
func TestCtrlCDiscardsAttachedImages(t *testing.T) {
	current := testModel(t)
	current.pendingImages = []domain.ImagePart{{URL: "data:image/png;base64,AAA"}}
	current.imageTasks = 1

	command, handled := current.handleKey(ctrlC())
	if !handled || quits(command) {
		t.Fatalf("handled = %v, 期望清空而不退出", handled)
	}
	if len(current.pendingImages) != 0 {
		t.Fatalf("pendingImages = %v, 期望清空", current.pendingImages)
	}
	if current.imageTasks != 0 {
		t.Fatalf("imageTasks = %d, 期望归零", current.imageTasks)
	}
}

// TestCtrlCDiscardsDraftInSlashMenu 验证斜杠菜单展开时 ctrl+c 也先清草稿。
func TestCtrlCDiscardsDraftInSlashMenu(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("/")
	current.syncSlashMenu()
	if !current.slashMenuVisible() {
		t.Fatal("斜杠菜单未展开，测试前提不成立")
	}

	command, handled := current.handleKey(ctrlC())
	if !handled || quits(command) {
		t.Fatalf("handled = %v, 期望清空而不退出", handled)
	}
	if value := current.composer.Value(); value != "" {
		t.Fatalf("composer = %q, 期望清空", value)
	}
	if current.slashMenuVisible() {
		t.Fatal("清空草稿后斜杠菜单应关闭")
	}
}

// TestCtrlCQuitsWithEmptyDraft 验证草稿为空时 ctrl+c 退出。
func TestCtrlCQuitsWithEmptyDraft(t *testing.T) {
	current := testModel(t)

	command, handled := current.handleKey(ctrlC())
	if !handled {
		t.Fatal("ctrl+c 未被处理")
	}
	if !quits(command) {
		t.Fatal("空输入框按 ctrl+c 应结束进程")
	}
}

// TestCtrlCQuitsWithBlankDraft 验证只有空白字符的草稿不算草稿。
func TestCtrlCQuitsWithBlankDraft(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("   \n\t")

	command, _ := current.handleKey(ctrlC())
	if !quits(command) {
		t.Fatal("空白草稿按 ctrl+c 应结束进程")
	}
}

// TestExitSlashCommandQuits 验证 /exit 斜杠命令结束进程。
func TestExitSlashCommandQuits(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("/exit")
	current.syncSlashMenu()
	if !current.slashMenuVisible() {
		t.Fatal("斜杠菜单未展开，测试前提不成立")
	}
	if !quits(current.acceptSlashSelection()) {
		t.Fatal("/exit 应结束进程")
	}
}

// TestExitSlashCommandRunsWhileTurnRunning 验证轮次运行中仍可执行 /exit。
func TestExitSlashCommandRunsWhileTurnRunning(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.composer.SetValue("/exit")

	matches := current.matchingSlashCommands()
	if len(matches) != 1 || matches[0].name != "exit" {
		t.Fatalf("matches = %v, 期望只匹配 exit 命令", matches)
	}
	if !current.slashCommandReady(matches[0]) {
		t.Fatal("运行中 /exit 应保持可用")
	}
	current.syncSlashMenu()
	if !quits(current.acceptSlashSelection()) {
		t.Fatal("运行中 /exit 应结束进程")
	}
}
