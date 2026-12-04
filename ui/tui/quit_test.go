package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// ctrlC 构造一次 ctrl+c 按键。
func ctrlC() tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyCtrlC}
}

// quits 判断按键命令是否要求结束进程。
//
// 等待第二次 ctrl+c 的命令会挂起到确认窗口结束，这类命令不算退出，
// 因此这里带超时执行，避免测试被窗口时长卡住。
func quits(command tea.Cmd) bool {
	if command == nil {
		return false
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- command() }()
	select {
	case message := <-done:
		_, ok := message.(tea.QuitMsg)
		return ok
	case <-time.After(50 * time.Millisecond):
		return false
	}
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

// TestCtrlCNeedsSecondPress 验证草稿为空时第一次 ctrl+c 只等待确认。
func TestCtrlCNeedsSecondPress(t *testing.T) {
	current := testModel(t)

	command, handled := current.handleKey(ctrlC())
	if !handled {
		t.Fatal("ctrl+c 未被处理")
	}
	if quits(command) {
		t.Fatal("第一次 ctrl+c 不应结束进程")
	}
	if !current.quitPending {
		t.Fatal("第一次 ctrl+c 应进入待确认状态")
	}
	if !strings.Contains(ansi.Strip(current.scrollContentView()), textQuitConfirmHint) {
		t.Fatal("待确认状态应在界面显示退出提示")
	}

	command, handled = current.handleKey(ctrlC())
	if !handled {
		t.Fatal("第二次 ctrl+c 未被处理")
	}
	if !quits(command) {
		t.Fatal("连续第二次 ctrl+c 应结束进程")
	}
}

// TestCtrlCConfirmResetByOtherKey 验证按下其他键会取消待确认的退出。
func TestCtrlCConfirmResetByOtherKey(t *testing.T) {
	current := testModel(t)

	current.handleKey(ctrlC())
	current.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if current.quitPending {
		t.Fatal("其他按键后不应继续等待退出确认")
	}
	if strings.Contains(ansi.Strip(current.scrollContentView()), textQuitConfirmHint) {
		t.Fatal("取消待确认后不应再显示退出提示")
	}
	// 重新计数：之后一次 ctrl+c 不能直接退出。
	command, _ := current.handleKey(ctrlC())
	if quits(command) {
		t.Fatal("确认被取消后，单次 ctrl+c 不应结束进程")
	}
}

// TestCtrlCConfirmExpires 验证确认窗口到点后自动收起提示。
func TestCtrlCConfirmExpires(t *testing.T) {
	current := testModel(t)

	current.handleKey(ctrlC())
	seq := current.quitPendingSeq
	message, _ := current.Update(quitConfirmExpiredMessage{seq: seq})
	current = message.(*model)
	if current.quitPending {
		t.Fatal("到期后不应继续等待退出确认")
	}
	if strings.Contains(ansi.Strip(current.scrollContentView()), textQuitConfirmHint) {
		t.Fatal("到期后不应再显示退出提示")
	}
	// 过期的消息不能影响新的确认。
}

// TestCtrlCNeedsSecondPressWithBlankDraft 验证只有空白字符的草稿同样需要两次。
func TestCtrlCNeedsSecondPressWithBlankDraft(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("   \n\t")

	command, _ := current.handleKey(ctrlC())
	if quits(command) || !current.quitPending {
		t.Fatal("空白草稿第一次 ctrl+c 应只等待确认")
	}
	command, _ = current.handleKey(ctrlC())
	if !quits(command) {
		t.Fatal("空白草稿连续第二次 ctrl+c 应结束进程")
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
