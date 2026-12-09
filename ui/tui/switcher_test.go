package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/jiawei666/egent/runtime"
)

// TestTabTogglesSwitcherAndEscClosesIt 验证 Tab 开关切换器，Esc 也能关闭。
func TestTabTogglesSwitcherAndEscClosesIt(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if !current.switcherOpen {
		t.Fatal("Tab 没有打开会话切换器")
	}

	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if current.switcherOpen {
		t.Fatal("再次按 Tab 应该关闭会话切换器")
	}

	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyEsc})
	current = updated.(*model)
	if current.switcherOpen {
		t.Fatal("Esc 应该关闭会话切换器")
	}
	// 关闭面板后 Esc 回到原本的语义：运行中取消轮次。
	if !current.running && current.activeTurnID != "" {
		t.Fatalf("turn id = %q, want cleared after close", current.activeTurnID)
	}
}

// TestTabCompletesSlashCommandBeforeSwitching 验证斜杠命令输入中 Tab 仍然补全。
func TestTabCompletesSlashCommandBeforeSwitching(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("/comp")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if current.switcherOpen {
		t.Fatal("斜杠命令补全时 Tab 不应打开会话切换器")
	}
	if got := current.composer.Value(); got != "/compact " {
		t.Fatalf("composer = %q, want completed command with trailing space", got)
	}
}

// TestTabNeverSendsDraft 验证输入框有内容时 Tab 只打开切换器，不发送也不排队。
func TestTabNeverSendsDraft(t *testing.T) {
	current := testModel(t)
	client := &slashTestClient{}
	current.client = client
	current.running = true
	current.activeTurnID = "turn-running"
	current.composer.SetValue("补一句")
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if !current.switcherOpen {
		t.Fatal("Tab 应打开会话切换器")
	}
	if got := current.composer.Value(); got != "补一句" {
		t.Fatalf("composer = %q, want draft kept", got)
	}
	if current.queuedCount != 0 {
		t.Fatalf("queued = %d, want 0 (Tab 不排队)", current.queuedCount)
	}
	if len(client.startedTurns) != 0 {
		t.Fatalf("started turns = %#v, want none", client.startedTurns)
	}
	if len(current.pendingSteers) != 0 {
		t.Fatalf("pending steers = %#v, want none", current.pendingSteers)
	}
}

// TestSwitcherSwitchFailureKeepsPanel 验证切换失败时面板留在原地并显示原因。
func TestSwitcherSwitchFailureKeepsPanel(t *testing.T) {
	current := testModel(t)
	// manager 为空时订阅会话直接失败，用来模拟切换失败。
	current.client = &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-a", Title: "A", TurnCount: 1},
		},
	}

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)

	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("回车没有返回切换命令")
	}
	updated, _ = current.Update(command())
	current = updated.(*model)

	if !current.switcherOpen {
		t.Fatal("切换失败后切换器应该保持打开")
	}
	if current.switcherError == nil {
		t.Fatal("切换失败后应记录错误原因")
	}
	if current.switcherSwitching {
		t.Fatal("切换失败后不应停留在切换中状态")
	}
	if sessionID := current.sessionID; sessionID != "session-test" {
		t.Fatalf("session = %q, want previous session kept", sessionID)
	}
}

// TestSwitcherEmptyState 验证没有可切换会话时给出空状态提示。
func TestSwitcherEmptyState(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-test", Title: "current", TurnCount: 1},
		},
	}

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)

	if len(current.switcherEntries) != 1 {
		t.Fatalf("entries = %#v, want only the current session", current.switcherEntries)
	}
	// 没有可切换会话时选中项落在"新建会话"上。
	if current.switcherSelectionID != switcherNewSessionID {
		t.Fatalf("selection = %q, want new session entry", current.switcherSelectionID)
	}
	menu := ansi.Strip(current.switcherView(current.width))
	for _, want := range []string{textSwitcherNewSession, "current", textSwitcherCurrent} {
		if !strings.Contains(menu, want) {
			t.Fatalf("switcher = %q, want %q", menu, want)
		}
	}
	// 回车进入目录输入，目录默认是当前工作目录。
	current.acceptSwitcherSelection()
	if !current.switcherCreating {
		t.Fatal("回车应进入新建会话的目录输入")
	}
	if got := current.composer.Value(); got != current.workingDirectory {
		t.Fatalf("directory = %q, want %q", got, current.workingDirectory)
	}
}

// TestSwitcherRowsGrowWithTerminalHeight 验证面板随终端高度展示更多会话行。
func TestSwitcherRowsGrowWithTerminalHeight(t *testing.T) {
	current := testModel(t)
	current.height = 24
	short := current.switcherRows()
	current.height = 60
	tall := current.switcherRows()
	if tall <= short {
		t.Fatalf("rows at 60 lines = %d, want more than %d at 24 lines", tall, short)
	}
	if short < switcherMinRows || tall > switcherMaxRows {
		t.Fatalf("rows = %d/%d, want within [%d, %d]", short, tall, switcherMinRows, switcherMaxRows)
	}
}

// TestSwitcherFiltersSelectionByIdentity 验证刷新后选中项按会话标识保持。
func TestSwitcherFiltersSelectionByIdentity(t *testing.T) {
	current := testModel(t)
	current.switcherOpen = true
	current.switcherEntries = []runtime.SessionEntry{
		{Session: domain.Session{ID: "session-test", TurnCount: 1}},
		{Session: domain.Session{ID: "session-a", TurnCount: 1}},
		{Session: domain.Session{ID: "session-b", TurnCount: 1}},
	}
	current.ensureSwitcherSelection()
	current.moveSwitcherSelection(1)
	if current.switcherSelectionID != "session-b" {
		t.Fatalf("selection = %q, want session-b", current.switcherSelectionID)
	}

	// 顺序变化后仍然选中同一个会话。
	current.handleSwitcherLoaded(switcherLoadedMessage{
		entries: []runtime.SessionEntry{
			{Session: domain.Session{ID: "session-b", TurnCount: 1}},
			{Session: domain.Session{ID: "session-test", TurnCount: 1}},
			{Session: domain.Session{ID: "session-a", TurnCount: 1}},
		},
	})
	if current.switcherSelectionID != "session-b" {
		t.Fatalf("selection = %q, want session-b kept after reorder", current.switcherSelectionID)
	}
	if index := current.switcherSelectedIndex(); index != 0 {
		t.Fatalf("selected index = %d, want 0 after reorder", index)
	}
}

// TestOccupiedSessionLocksComposer 验证会话被占用时输入框封住并显示占用进程。
func TestOccupiedSessionLocksComposer(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.occupancy = runtime.SessionOccupancy{Held: true, PID: 4242}
	current.composer.SetValue("继续改一下")
	current.composer.CursorEnd()

	// 普通输入不再进入输入框。
	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	current = updated.(*model)
	if got := current.composer.Value(); got != "继续改一下" {
		t.Fatalf("composer = %q, want locked content kept", got)
	}
	// 回车不会发送，也不会触发刷新。
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command != nil {
		t.Fatal("封住的输入框不应响应回车")
	}
	// ctrl+g 才是主动刷新。
	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	current = updated.(*model)
	if command == nil {
		t.Fatal("ctrl+g 应触发占用刷新")
	}
	if _, ok := command().(occupancyLoadedMessage); !ok {
		t.Fatalf("command message = %T, want occupancyLoadedMessage", command())
	}
	if current.findBlock("notice:session-occupied") != nil {
		t.Fatal("不应往 transcript 写占用提示")
	}

	// 锁定提示出现在输入卡片里，带上占用进程号。
	card := ansi.Strip(current.composerFrame())
	want := fmt.Sprintf(textSessionOccupiedLine, 4242)
	if !strings.Contains(card, want) {
		t.Fatalf("composer frame = %q, want %q", card, want)
	}
	if strings.Contains(card, "继续改一下") {
		t.Fatalf("composer frame = %q, want draft hidden while locked", card)
	}
	if height := strings.Count(current.View(), "\n") + 1; height > current.height {
		t.Fatalf("View() height = %d, terminal height = %d", height, current.height)
	}

	// Tab 仍然可以打开会话切换器，方便换到别的会话。
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if !current.switcherOpen {
		t.Fatal("封住输入框时 Tab 仍应打开会话切换器")
	}
	current.closeSwitcher()

	// 占用释放后恢复编辑，草稿还在。
	current.occupancy = runtime.SessionOccupancy{}
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("!")})
	current = updated.(*model)
	if got := current.composer.Value(); got != "继续改一下!" {
		t.Fatalf("composer = %q, want editing restored", got)
	}
}

// TestOccupancyManualRefresh 验证占用状态只按需刷新，不做后台轮询。
func TestOccupancyManualRefresh(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{
		occupancy: runtime.SessionOccupancy{Held: true, PID: 9},
	}
	current.sessionID = "session-busy"
	current.occupancy = runtime.SessionOccupancy{Held: true, PID: 9}
	current.composer.SetValue("草稿还在")
	current.composer.CursorEnd()

	// 被占用时 ctrl+g 触发一次主动检查。
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	current = updated.(*model)
	if command == nil {
		t.Fatal("Enter 应触发一次占用刷新")
	}
	message, ok := command().(occupancyLoadedMessage)
	if !ok {
		t.Fatalf("command message = %T, want occupancyLoadedMessage", command())
	}
	if !message.occupancy.Held || message.occupancy.PID != 9 {
		t.Fatalf("occupancy = %#v, want still held", message.occupancy)
	}
	updated, _ = current.Update(message)
	current = updated.(*model)
	if !current.inputLocked() {
		t.Fatal("仍被占用时输入框应保持封锁")
	}

	// 对方释放后再按一次 ctrl+g 就恢复输入。
	current.client.(*slashTestClient).occupancy = runtime.SessionOccupancy{}
	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)
	if current.inputLocked() {
		t.Fatal("占用释放后输入框应恢复可编辑")
	}
	if got := current.composer.Value(); got != "草稿还在" {
		t.Fatalf("composer = %q, want draft kept", got)
	}
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("!")})
	current = updated.(*model)
	if got := current.composer.Value(); got != "草稿还在!" {
		t.Fatalf("composer = %q, want editing restored", got)
	}
}

// TestSessionSwitchAppliesOccupancy 验证切到被占用的会话后立即进入只读状态。
func TestSessionSwitchAppliesOccupancy(t *testing.T) {
	current := testModel(t)
	manager := runtime.NewManager()
	client := &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-busy", Title: "busy", TurnCount: 2},
		},
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{ID: "session-busy", Title: "busy"},
			Occupancy: runtime.SessionOccupancy{
				Held: true,
				PID:  31337,
			},
		},
		manager: manager,
	}
	current.client = client
	t.Cleanup(current.close)

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)
	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	updated, command = current.Update(command())
	current = updated.(*model)

	if current.sessionID != "session-busy" {
		t.Fatalf("session = %q, want session-busy", current.sessionID)
	}
	if !current.occupancy.Held || current.occupancy.PID != 31337 {
		t.Fatalf("occupancy = %#v, want held by pid 31337", current.occupancy)
	}
	if !current.inputLocked() {
		t.Fatal("被占用的会话切换后应立即封住输入框")
	}
}

// TestSwitcherTimeLabelIsCompact 验证时间标签当天只显示时分，更早显示月日。
func TestSwitcherTimeLabelIsCompact(t *testing.T) {
	now := time.Date(2026, 12, 3, 21, 40, 0, 0, time.Local)
	if got := switcherTimeLabel(time.Date(2026, 12, 3, 9, 5, 0, 0, time.Local), now); got != "09:05" {
		t.Fatalf("today label = %q, want 09:05", got)
	}
	if got := switcherTimeLabel(time.Date(2025, 3, 14, 9, 5, 0, 0, time.Local), now); got != "03-14" {
		t.Fatalf("older label = %q, want 03-14", got)
	}
}

// TestDeleteClosesSelectedSession 验证 Delete 关闭选中的会话并从列表移除。
func TestDeleteClosesSelectedSession(t *testing.T) {
	client := &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-test", Title: "current", TurnCount: 1},
			{ID: "session-a", Title: "A", TurnCount: 2},
			{ID: "session-b", Title: "B", TurnCount: 3},
		},
	}
	current := testModel(t)
	current.client = client
	t.Cleanup(current.close)

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)
	if current.switcherSelectionID != "session-a" {
		t.Fatalf("selection = %q, want session-a", current.switcherSelectionID)
	}

	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyDelete})
	current = updated.(*model)
	if command == nil {
		t.Fatal("Delete 没有返回关闭命令")
	}
	updated, command = current.Update(command())
	current = updated.(*model)

	if len(client.closedSessions) != 1 || client.closedSessions[0] != "session-a" {
		t.Fatalf("closed = %#v, want session-a", client.closedSessions)
	}
	for _, entry := range current.switcherEntries {
		if entry.Session.ID == "session-a" {
			t.Fatalf("entries = %#v, want session-a removed", current.switcherEntries)
		}
	}
	if current.switcherSelectionID != "session-b" {
		t.Fatalf("selection = %q, want moved to session-b", current.switcherSelectionID)
	}
	if command == nil {
		t.Fatal("关闭成功后应重新加载列表")
	}
	// 关闭后继续刷新也不会把会话带回来。
	updated, _ = current.Update(command())
	current = updated.(*model)
	for _, entry := range current.switcherEntries {
		if entry.Session.ID == "session-a" {
			t.Fatalf("entries after reload = %#v, want closed session gone", current.switcherEntries)
		}
	}
	// 结果只出现在面板里的临时提示中，不进 transcript。
	if current.switcherNotice != fmt.Sprintf(textSwitcherClosedFormat, "A") {
		t.Fatalf("notice = %q, want close hint", current.switcherNotice)
	}
	if transcript := ansi.Strip(current.transcriptView()); strings.Contains(
		transcript,
		textSwitcherClosedFormat,
	) || strings.Contains(transcript, "已关闭会话") {
		t.Fatalf("transcript = %q, want no close notice written", transcript)
	}
	if panel := ansi.Strip(current.switcherView(current.width)); !strings.Contains(
		panel,
		fmt.Sprintf(textSwitcherClosedFormat, "A"),
	) {
		t.Fatalf("panel = %q, want close hint", panel)
	}

	// 提示到期后自己消失。
	updated, _ = current.Update(switcherNoticeExpiredMessage{
		seq: current.switcherNoticeSeq,
	})
	current = updated.(*model)
	if current.switcherNotice != "" {
		t.Fatalf("notice = %q, want cleared after expiry", current.switcherNotice)
	}
	if panel := ansi.Strip(current.switcherView(current.width)); strings.Contains(
		panel,
		"已关闭会话",
	) {
		t.Fatalf("panel = %q, want hint removed", panel)
	}
}

// TestDeleteOnCurrentSessionDoesNothing 验证当前会话不可选，Delete 不会关掉它。
func TestDeleteOnCurrentSessionDoesNothing(t *testing.T) {
	client := &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-test", Title: "current", TurnCount: 1},
		},
	}
	current := testModel(t)
	current.client = client
	t.Cleanup(current.close)

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)

	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyDelete})
	current = updated.(*model)
	if command != nil {
		t.Fatal("当前会话不可选，Delete 不应发起关闭")
	}
	if len(client.closedSessions) != 0 {
		t.Fatalf("closed = %#v, want nothing closed", client.closedSessions)
	}
}

// TestDeleteReportsFailureInPanel 验证关闭失败时在面板里显示原因。
func TestDeleteReportsFailureInPanel(t *testing.T) {
	client := &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-test", Title: "current", TurnCount: 1},
			{ID: "session-a", Title: "A", TurnCount: 2},
		},
		closeErr: fmt.Errorf("storage: session is busy"),
	}
	current := testModel(t)
	current.client = client
	t.Cleanup(current.close)

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)
	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyDelete})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)

	if current.switcherError == nil {
		t.Fatal("关闭失败后应记录错误原因")
	}
	if len(current.switcherEntries) != 2 {
		t.Fatalf("entries = %#v, want session kept after failure", current.switcherEntries)
	}
}

// TestNewSessionEntryPromptsDirectory 验证"新建会话"以当前目录为默认值进入输入。
func TestNewSessionEntryPromptsDirectory(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-test", Title: "current", TurnCount: 1},
			{ID: "session-a", Title: "A", TurnCount: 2},
		},
	}
	current.composer.SetValue("写了一半的草稿")
	current.composer.CursorEnd()
	t.Cleanup(current.close)

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)

	// 上移一格就是顶部的"新建会话"入口（中间的当前会话会被跳过）。
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyUp})
	current = updated.(*model)
	if current.switcherSelectionID != switcherNewSessionID {
		t.Fatalf("selection = %q, want new session entry", current.switcherSelectionID)
	}

	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if !current.switcherCreating {
		t.Fatal("回车应进入目录输入")
	}
	if got := current.composer.Value(); got != current.workingDirectory {
		t.Fatalf("directory = %q, want current dir %q", got, current.workingDirectory)
	}
	if panel := ansi.Strip(current.switcherView(current.width)); !strings.Contains(
		panel,
		textSwitcherDirectoryHint,
	) {
		t.Fatalf("panel = %q, want directory hint", panel)
	}

	// Esc 退回列表并恢复原草稿。
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyEsc})
	current = updated.(*model)
	if current.switcherCreating {
		t.Fatal("Esc 应退出目录输入")
	}
	if got := current.composer.Value(); got != "写了一半的草稿" {
		t.Fatalf("composer = %q, want draft restored", got)
	}
	if !current.switcherOpen {
		t.Fatal("Esc 只应退回列表，不应关闭面板")
	}
}

// TestNewSessionTabCompletesDirectory 验证目录输入支持 Tab 补全。
func TestNewSessionTabCompletesDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "work"), 0o755); err != nil {
		t.Fatalf("mkdir error = %v", err)
	}

	current := testModel(t)
	current.client = &slashTestClient{}
	current.switcherOpen = true
	current.beginNewSession()
	current.composer.SetValue(filepath.Join(root, "wo"))
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if got := current.composer.Value(); got !=
		filepath.Join(root, "work")+string(os.PathSeparator) {
		t.Fatalf("composer = %q, want completed directory with slash", got)
	}
}

// TestNewSessionCreatesSessionInDirectory 验证确认后按输入目录开始新会话。
func TestNewSessionCreatesSessionInDirectory(t *testing.T) {
	root := t.TempDir()
	current := testModel(t)
	current.client = &slashTestClient{}
	current.addUserBlock("上一段对话", "")
	t.Cleanup(current.close)

	current.switcherOpen = true
	current.beginNewSession()
	current.composer.SetValue(root)
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)

	if current.workingDirectory != root {
		t.Fatalf("working dir = %q, want %q", current.workingDirectory, root)
	}
	if current.sessionID != "" {
		t.Fatalf("session = %q, want lazy new session", current.sessionID)
	}
	if current.switcherOpen {
		t.Fatal("新建会话后面板应关闭")
	}
	if got := current.composer.Value(); got != "" {
		t.Fatalf("composer = %q, want cleared", got)
	}
	if transcript := ansi.Strip(current.transcriptView()); strings.Contains(
		transcript,
		"上一段对话",
	) {
		t.Fatalf("transcript = %q, want cleared history", transcript)
	}
}

// TestNewSessionRejectsMissingDirectory 验证目录不存在时报错并留在输入状态。
func TestNewSessionRejectsMissingDirectory(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.switcherOpen = true
	current.beginNewSession()
	current.composer.SetValue(filepath.Join(t.TempDir(), "missing"))
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if current.switcherError == nil {
		t.Fatal("目录不存在时应给出错误")
	}
	if !current.switcherCreating {
		t.Fatal("目录非法时应留在输入状态")
	}
	if !current.switcherOpen || current.sessionID != "session-test" {
		t.Fatalf("session = %q, want current session kept", current.sessionID)
	}
}

// TestBusyStartShowsError 验证拿不到轮次名额时如实报错，不改写成插话。
func TestBusyStartShowsError(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{
		startErr: apperrors.ErrRuntimeSessionBusy,
	}
	current.sessionReady = true
	t.Cleanup(current.close)

	current.composer.SetValue("再来一轮")
	current.composer.CursorEnd()
	if command := current.submit(); command == nil {
		t.Fatal("submit() returned no command")
	}

	current.handleTurnStarted(turnStartedMessage{
		err: apperrors.ErrRuntimeSessionBusy,
	})

	if current.running || current.starting {
		t.Fatalf("running = %v starting = %v, want idle", current.running, current.starting)
	}
	block := current.findBlock("error:start-turn")
	if block == nil {
		t.Fatal("应当留下启动失败的错误块")
	}
	if !strings.Contains(block.text, apperrors.ErrRuntimeSessionBusy.Error()) {
		t.Fatalf("error block = %q, want busy reason", block.text)
	}
	if got := current.composer.Value(); got != "" {
		t.Fatalf("composer = %q, want no draft restore", got)
	}
}

// TestDirectoryInputUsesSpecialStyle 验证目录输入有独立标签和下划线样式。
func TestDirectoryInputUsesSpecialStyle(t *testing.T) {
	current := testModel(t)
	current.switcherOpen = true
	normal := current.composer.FocusedStyle.Text

	current.beginNewSession()
	lines := current.composerContentLines(60)
	if len(lines) == 0 || !strings.Contains(ansi.Strip(lines[0]), textSwitcherDirectoryLabel) {
		t.Fatalf("composer lines = %#v, want directory label first", lines)
	}
	if !current.composer.FocusedStyle.Text.GetUnderline() {
		t.Fatal("目录输入应带下划线样式")
	}
	if current.composer.FocusedStyle.Text.GetForeground() == normal.GetForeground() {
		t.Fatal("目录输入应使用区别于普通正文的颜色")
	}
	if got := composerBodyRows(current); got != 2 {
		t.Fatalf("composer height = %d, want label + one input line", got)
	}

	current.setDirectoryInput(false)
	if current.composer.FocusedStyle.Text.GetUnderline() {
		t.Fatal("退出目录输入后应恢复普通样式")
	}
	lines = current.composerContentLines(60)
	if len(lines) > 0 && strings.Contains(ansi.Strip(lines[0]), textSwitcherDirectoryLabel) {
		t.Fatalf("composer lines = %#v, want label removed", lines)
	}
}

// runBatch 执行 Batch 命令并应用其中的消息，返回更新后的模型。
func runBatch(t *testing.T, current *model, command tea.Cmd) *model {
	t.Helper()
	if command == nil {
		return current
	}
	message := command()
	batch, ok := message.(tea.BatchMsg)
	if !ok {
		updated, _ := current.Update(message)
		return updated.(*model)
	}
	for _, item := range batch {
		if item == nil {
			continue
		}
		updated, _ := current.Update(item())
		current = updated.(*model)
	}
	return current
}

// TestSwitcherHoldsSwitchedSession 验证切换会话时持有新的、不释放旧的。
//
// 占用跟着进程走：切走的会话仍由本进程持有，直到进程退出。
func TestSwitcherHoldsSwitchedSession(t *testing.T) {
	manager := runtime.NewManager()
	// 先关掉订阅，让切换后的事件等待立即结束，测试里才能同步执行批次。
	subscription, err := manager.SubscribeSession(context.Background(), "session-a")
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}
	subscription.Close()

	client := &slashTestClient{manager: manager, occupancy: runtime.SessionOccupancy{}}
	current := testModel(t)
	current.client = client
	current.sessionID = "session-old"
	t.Cleanup(current.close)

	updated, command := current.Update(sessionResumedMessage{
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{ID: "session-a", Title: "A"},
		},
		subscription: subscription,
		entry:        runtime.SessionEntry{Session: domain.Session{ID: "session-a"}},
	})
	current = updated.(*model)
	current = runBatch(t, current, command)

	if len(client.heldSessions) != 1 || client.heldSessions[0] != "session-a" {
		t.Fatalf("held = %#v, want session-a", client.heldSessions)
	}
}

// TestHoldFailureLocksComposer 验证持有的会话被别的进程占着时立刻锁输入框。
func TestHoldFailureLocksComposer(t *testing.T) {
	client := &slashTestClient{occupancy: runtime.SessionOccupancy{Held: true, PID: 77}}
	current := testModel(t)
	current.client = client
	current.sessionID = "session-busy"

	command := current.handleSessionHold(sessionHoldMessage{
		sessionID: "session-busy",
		err:       apperrors.ErrRuntimeSessionOccupied,
	})
	if command == nil {
		t.Fatal("占用冲突时应触发一次占用检查")
	}
	message, ok := command().(occupancyLoadedMessage)
	if !ok {
		t.Fatalf("command message = %T, want occupancyLoadedMessage", command())
	}
	updated, _ := current.Update(message)
	current = updated.(*model)
	if !current.inputLocked() || current.occupancy.PID != 77 {
		t.Fatalf("occupancy = %#v, want locked by pid 77", current.occupancy)
	}
}

// TestOccupancyReleaseReacquiresHold 验证占用释放后 Ctrl+G 会重新取得持有。
func TestOccupancyReleaseReacquiresHold(t *testing.T) {
	client := &slashTestClient{}
	current := testModel(t)
	current.client = client
	current.sessionID = "session-free"

	command := current.handleOccupancyLoaded(occupancyLoadedMessage{})
	if command == nil {
		t.Fatal("占用已释放时应尝试重新持有")
	}
	message, ok := command().(sessionHoldMessage)
	if !ok || message.sessionID != "session-free" {
		t.Fatalf("command message = %#v, want hold request", message)
	}
}

// TestSwitcherGroupsSameDirectoryOnce 验证同一目录只出现一个分组标题。
//
// 会话按更新时间倒序，同一目录可能被别的目录隔开；分组要按目录归并，
// 而不是只合并相邻项。
func TestSwitcherGroupsSameDirectoryOnce(t *testing.T) {
	current := testModel(t)
	current.workingDirectory = "/work/alpha"
	current.switcherOpen = true
	current.switcherEntries = []runtime.SessionEntry{
		{Session: domain.Session{ID: "a", Title: "A", WorkingDir: "/work/alpha"}},
		{Session: domain.Session{ID: "b", Title: "B", WorkingDir: "/work/beta"}},
		{Session: domain.Session{ID: "c", Title: "C", WorkingDir: "/work/alpha"}},
	}

	rows := current.switcherLayoutRows()
	headers := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.header != "" {
			headers = append(headers, row.header)
		}
	}
	if len(headers) != 2 || headers[0] != "/work/alpha" || headers[1] != "/work/beta" {
		t.Fatalf("headers = %#v, want alpha once then beta", headers)
	}

	// 同组会话按原顺序排在标题后面。
	menu := ansi.Strip(current.switcherView(current.width))
	alphaAt := strings.Index(menu, "/work/alpha")
	betaAt := strings.Index(menu, "/work/beta")
	if alphaAt < 0 || betaAt < 0 || strings.Count(menu, "/work/alpha") != 1 {
		t.Fatalf("switcher = %q, want a single alpha group", menu)
	}
	if !strings.Contains(menu, "A") || !strings.Contains(menu, "C") {
		t.Fatalf("switcher = %q, want both alpha sessions listed", menu)
	}
}

// TestOccupancyRefreshKeys 验证占用刷新接受多个快捷键。
func TestOccupancyRefreshKeys(t *testing.T) {
	keys := []tea.KeyMsg{
		{Type: tea.KeyCtrlG},
		{Type: tea.KeyF5},
	}
	for _, key := range keys {
		if !isOccupancyRefreshKey(key) {
			t.Fatalf("key %q 应触发占用刷新", key.String())
		}
	}
	// 普通字母和 Ctrl+R 都不再触发刷新。
	if isOccupancyRefreshKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}}) {
		t.Fatal("小写 r 不应触发刷新")
	}
	if isOccupancyRefreshKey(tea.KeyMsg{Type: tea.KeyCtrlR}) {
		t.Fatal("Ctrl+R 不再兼容")
	}
}

// TestSwitcherMoveFollowsDisplayOrder 验证上下键按界面顺序移动。
//
// 会话按更新时间倒序，界面按目录重排；方向键若沿用数据顺序，选中项会在
// 视觉上跳过好几个会话。
func TestSwitcherMoveFollowsDisplayOrder(t *testing.T) {
	current := testModel(t)
	current.switcherOpen = true
	current.switcherEntries = []runtime.SessionEntry{
		{Session: domain.Session{ID: "a1", Title: "A1", WorkingDir: "/work/alpha"}},
		{Session: domain.Session{ID: "b1", Title: "B1", WorkingDir: "/work/beta"}},
		{Session: domain.Session{ID: "a2", Title: "A2", WorkingDir: "/work/alpha"}},
		{Session: domain.Session{ID: "c1", Title: "C1", WorkingDir: "/work/gamma"}},
	}

	// 界面顺序：新建会话、A1、A2、B1、C1。
	current.ensureSwitcherSelection()
	if current.switcherSelectionID != "a1" {
		t.Fatalf("初始选中 = %q, want a1", current.switcherSelectionID)
	}
	steps := []string{"a2", "b1", "c1", switcherNewSessionID, "a1"}
	for _, want := range steps {
		current.moveSwitcherSelection(1)
		if current.switcherSelectionID != want {
			t.Fatalf("下移到 %q, want %q（界面顺序）", current.switcherSelectionID, want)
		}
	}
	// 反向移动回到上一项。
	current.moveSwitcherSelection(-1)
	if current.switcherSelectionID != switcherNewSessionID {
		t.Fatalf("上移到 %q, want new session entry", current.switcherSelectionID)
	}
}

// TestNewSessionRetitlesWindow 验证按新目录新建会话后更新窗口标题。
//
// 会话列表按工作目录分组，换目录等于换项目，标题要跟着走。
func TestNewSessionRetitlesWindow(t *testing.T) {
	root := t.TempDir()
	current := testModel(t)
	current.client = &slashTestClient{}
	t.Cleanup(current.close)

	current.switcherOpen = true
	current.beginNewSession()
	current.composer.SetValue(root)
	current.composer.CursorEnd()

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)

	if got, want := current.windowTitle(), "egent ("+filepath.Base(root)+")"; got != want {
		t.Fatalf("window title = %q, want %q", got, want)
	}
	if !hasWindowTitleCommand(t, command) {
		t.Fatal("new session must retitle the terminal window")
	}
}

// TestSwitcherNestsSubagentSessions 验证子代理会话挂在所属主会话下面。
func TestSwitcherNestsSubagentSessions(t *testing.T) {
	current := testModel(t)
	current.switcherOpen = true
	current.workingDirectory = "/work/alpha"
	current.switcherEntries = []runtime.SessionEntry{
		{Session: domain.Session{ID: "main-a", Title: "main task", WorkingDir: "/work/alpha", TurnCount: 2}},
		{Session: domain.Session{ID: "child-a", Title: "sub_read", WorkingDir: "/work/alpha", TurnCount: 1, ParentSessionID: "main-a"}},
		{Session: domain.Session{ID: "other", Title: "other task", WorkingDir: "/work/alpha", TurnCount: 3}},
	}

	rows := current.switcherLayoutRows()
	depth := make(map[string]int, len(rows))
	for _, row := range rows {
		if row.header == "" {
			depth[current.switcherEntries[row.index].Session.ID] = row.depth
		}
	}
	if depth["main-a"] != 0 || depth["other"] != 0 || depth["child-a"] != 1 {
		t.Fatalf("depths = %#v, want only the child nested", depth)
	}

	// 子会话紧跟主会话，不能排到别的会话后面。
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.header == "" {
			order = append(order, current.switcherEntries[row.index].Session.ID)
		}
	}
	if strings.Join(order, ",") != "main-a,child-a,other" {
		t.Fatalf("order = %v, want child right below its parent", order)
	}

	menu := ansi.Strip(current.switcherView(current.width))
	if !strings.Contains(menu, textSwitcherBranch+" sub_read") {
		t.Fatalf("switcher = %q, want the child indented with a branch", menu)
	}
	// 方向键顺序走界面顺序：主会话后面就是它的子会话。
	current.ensureSwitcherSelection()
	if current.switcherSelectionID != "main-a" {
		t.Fatalf("selection = %q, want main-a", current.switcherSelectionID)
	}
	current.moveSwitcherSelection(1)
	if current.switcherSelectionID != "child-a" {
		t.Fatalf("selection = %q, want child-a", current.switcherSelectionID)
	}
}

// TestSwitcherEmphasizesCurrentSession 验证当前会话用强调色标出，不再整行压暗。
func TestSwitcherEmphasizesCurrentSession(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.switcherOpen = true
	current.switcherEntries = []runtime.SessionEntry{
		{Session: domain.Session{ID: "session-test", Title: "current task", TurnCount: 2}},
		{Session: domain.Session{ID: "other", Title: "other task", TurnCount: 3}},
	}
	current.theme = newTheme()

	view := current.switcherView(current.width)
	if !strings.Contains(view, current.theme.directory.Render("current task")) {
		t.Fatalf("switcher = %q, want the current title in accent", view)
	}
	if strings.Contains(view, current.theme.faint.Render("current task")) {
		t.Fatalf("switcher = %q, want the current row not dimmed", view)
	}
	if !strings.Contains(
		view,
		current.theme.directory.Bold(true).Render(textSwitcherCurrent),
	) {
		t.Fatalf("switcher = %q, want the current tag in bold accent", view)
	}
	// 其他会话保持弱化，当前会话才有视觉差异。
	if !strings.Contains(view, current.theme.muted.Render("other task")) {
		t.Fatalf("switcher = %q, want other sessions muted", view)
	}
}

// TestSwitcherSwitchesIntoSubagentSession 验证切换器可以进入子代理会话。
func TestSwitcherSwitchesIntoSubagentSession(t *testing.T) {
	client := &slashTestClient{
		sessions: []domain.Session{
			{ID: "session-main", Title: "main task", AgentType: domain.AgentTypeMain, TurnCount: 2},
			{
				ID:              "child-a",
				Title:           "sub_read login",
				AgentType:       domain.AgentTypeSub,
				TurnCount:       1,
				ParentSessionID: "session-main",
			},
		},
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{
				ID:              "child-a",
				Title:           "sub_read login",
				AgentType:       domain.AgentTypeSub,
				ParentSessionID: "session-main",
			},
			Messages: []domain.Message{{
				ID:        "child-message",
				Role:      domain.RoleUser,
				Parts:     []domain.ContentPart{domain.TextPart{Text: "child question"}},
				CreatedAt: time.Now(),
			}},
		},
		manager: runtime.NewManager(),
	}
	current := testModel(t)
	current.client = client
	t.Cleanup(current.close)

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	updated, _ = current.Update(command())
	current = updated.(*model)
	// 默认选中第一个顶层会话，向下移动到它名下的子代理会话。
	if current.switcherSelectionID != "session-main" {
		t.Fatalf("selection = %q, want session-main", current.switcherSelectionID)
	}
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyDown})
	current = updated.(*model)
	if current.switcherSelectionID != "child-a" {
		t.Fatalf("selection = %q, want child-a", current.switcherSelectionID)
	}

	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("回车没有返回切换命令")
	}
	updated, _ = current.Update(command())
	current = updated.(*model)
	if current.sessionID != "child-a" {
		t.Fatalf("session = %q, want child-a", current.sessionID)
	}
	if current.agentType != domain.AgentTypeSub {
		t.Fatalf("agent type = %q, want sub", current.agentType)
	}
	if transcript := plainTranscript(current); !strings.Contains(transcript, "child question") {
		t.Fatalf("transcript = %q, want child history", transcript)
	}
	if current.switcherOpen {
		t.Fatal("切换成功后切换器应关闭")
	}
}
