package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// TestWelcomeAdaptsToTerminalWidth 验证欢迎页从宽到窄的整条形态链。
//
// 这条链是用户打开界面看到的第一屏，三个宽度档位是同一件事的三个分支：
// 宽屏用大字标 + 快捷键方框，中屏换紧凑标记，窄屏退化成单行提示。它们共享
// 同一条约束——每一行都不许超出终端宽度，快捷键方框按内容宽度居中且始终
// 窄于输入卡片。把档位拆成多个测试会让同一条约束被重复断言三次，却仍然
// 测不出「换档时方框和输入卡片的相对宽度」这种跨档关系。
func TestWelcomeAdaptsToTerminalWidth(t *testing.T) {
	// 宽屏：大字标 + 完整快捷键方框。
	wide := testModel(t)
	wideView := ansi.Strip(wide.welcomeView(80))
	if !strings.Contains(wideView, welcomeWideLogo[0]) {
		t.Fatalf("wide welcome = %q, want six-line wordmark", wideView)
	}
	if full := ansi.Strip(wide.View()); !strings.Contains(full, welcomeWideLogo[0]) {
		t.Fatalf("full view = %q, want welcome wordmark", full)
	}
	if strings.Contains(wideView, wide.workingDirectory) {
		t.Fatalf("wide welcome = %q, want directory moved to footer", wideView)
	}
	for _, want := range []string{
		textWelcomeSubtitle,
		textWelcomeShortcutsTitle,
		textWelcomeShortcutSlash,
		textWelcomeShortcutTab,
		textWelcomeShortcutEnter,
		textWelcomeShortcutEsc,
		textWelcomeShortcutQuit,
		"╭",
		"╰",
	} {
		if !strings.Contains(wideView, want) {
			t.Fatalf("wide welcome = %q, want %q", wideView, want)
		}
	}
	assertWelcomeWidth(t, wideView, 80)

	// 中屏：换成紧凑标记，大字标不再出现。
	compact := ansi.Strip(wide.welcomeView(40))
	if !strings.Contains(compact, welcomeCompactLogo[1]) {
		t.Fatalf("compact welcome = %q, want compact mark", compact)
	}
	if strings.Contains(compact, welcomeWideLogo[0]) {
		t.Fatalf("compact welcome = %q, want wide wordmark hidden", compact)
	}
	assertWelcomeWidth(t, compact, 40)

	// 窄屏：只剩纯文本字标和单行快捷键提示，不留被截断的边框。
	narrow := ansi.Strip(wide.welcomeView(24))
	if !strings.Contains(narrow, "egent") {
		t.Fatalf("narrow welcome = %q, want plain wordmark", narrow)
	}
	if !strings.Contains(narrow, "Tab switch sessions") {
		t.Fatalf("narrow welcome = %q, want single-line hint", narrow)
	}
	if strings.Contains(narrow, "╭") {
		t.Fatalf("narrow welcome = %q, want no truncated box", narrow)
	}
	assertWelcomeWidth(t, narrow, 24)

	// 跨档约束：每个宽度下快捷键方框按内容宽度居中，且窄于输入卡片。
	for _, width := range []int{120, 96, 60, 44} {
		current := testModel(t)
		current.width = width
		current.height = 30
		current.relayout()

		welcome := ansi.Strip(current.welcomeView(width))
		boxTop := welcomeEdgeLine(t, welcome, "╭")
		if want := welcomeShortcutContentWidth() + welcomeShortcutBoxFrame; boxTop.width != want {
			t.Fatalf(
				"width %d: shortcut box width = %d, want natural width %d",
				width,
				boxTop.width,
				want,
			)
		}
		left := boxTop.indent
		right := width - boxTop.indent - boxTop.width
		if left-right > 1 || right-left > 1 {
			t.Fatalf(
				"width %d: shortcut box left=%d right=%d, want centered",
				width,
				left,
				right,
			)
		}
		card := welcomeEdgeLine(t, ansi.Strip(current.composerFrame()), "╭")
		if boxTop.width >= card.width {
			t.Fatalf(
				"width %d: shortcut box width = %d, want narrower than the composer card %d",
				width,
				boxTop.width,
				card.width,
			)
		}
	}
}

// edgeLine 是界面里一条边框行的缩进和可见宽度。
type edgeLine struct {
	// indent 是左侧空格数。
	indent int
	// width 是去掉右侧空白后的可见宽度。
	width int
}

// welcomeEdgeLine 找出以指定字符开头的边框行并量出缩进和宽度。
func welcomeEdgeLine(t *testing.T, view string, prefix string) edgeLine {
	t.Helper()
	for _, line := range strings.Split(view, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		return edgeLine{
			indent: len(line) - len(trimmed),
			width:  lipgloss.Width(strings.TrimRight(trimmed, " ")),
		}
	}
	t.Fatalf("no border line starting with %q in %q", prefix, view)
	return edgeLine{}
}

// TestWelcomeRemainsAboveMessages 验证欢迎块不会在首条消息后消失。
func TestWelcomeRemainsAboveMessages(t *testing.T) {
	current := testModel(t)
	current.addUserBlock("first request", "")

	transcript := ansi.Strip(current.transcriptView())
	welcomeIndex := strings.Index(transcript, textWelcomeSubtitle)
	messageIndex := strings.Index(transcript, "first request")
	t.Logf("transcript with welcome:\n%s", transcript)
	if welcomeIndex < 0 {
		t.Fatalf("transcript = %q, want persistent welcome", transcript)
	}
	if messageIndex < 0 {
		t.Fatalf("transcript = %q, want user message", transcript)
	}
	if welcomeIndex >= messageIndex {
		t.Fatalf("transcript = %q, want welcome above user message", transcript)
	}
}

// assertWelcomeWidth 验证欢迎页每一行都不超过指定宽度。
func assertWelcomeWidth(t *testing.T, value string, width int) {
	t.Helper()
	for _, line := range strings.Split(value, "\n") {
		if current := ansi.StringWidth(line); current > width {
			t.Fatalf(
				"welcome line width = %d, want <= %d: %q",
				current,
				width,
				line,
			)
		}
	}
}

// TestMCPStatusLifecycle 验证 MCP 启动状态从加载、出结果、到自动让位的整条链路。
//
// 这是用户唯一能感知 MCP 的地方，四个状态是同一个字段的四种取值：
// 无配置不占位 → 加载中只给提示 → 出结果给数量与失败清单 → 定时器到点让位。
// 拆成单点测试会各自手动摆字段，测不出「加载中被结果覆盖后加载提示确实消失」
// 这类状态迁移；链测试按真实消息驱动，覆盖的是迁移而不是快照。
func TestMCPStatusLifecycle(t *testing.T) {
	current := testModel(t)

	// 没有 MCP 配置时不占位。
	if status := current.mcpStatusView(current.width); status != "" {
		t.Fatalf("status = %q, want empty without MCP config", status)
	}

	// 加载中：只有加载提示，没有失败行。
	current.mcpLoading = true
	loading := ansi.Strip(current.mcpStatusView(current.width))
	if !strings.Contains(loading, textMCPStatusLoading) {
		t.Fatalf("status = %q, want the loading hint", loading)
	}
	if strings.Contains(loading, textMCPStatusFailure) {
		t.Fatalf("status = %q, want no failure lines while loading", loading)
	}

	// 出结果：加载提示让位，就绪数量与失败清单同时出现，并安排自动隐藏。
	updated, command := current.Update(mcpLoadedMessage{result: MCPLoadResult{
		ReadyServers: 2,
		Tools:        20,
		Failures:     []string{"github（connect server: connection refused）"},
	}})
	current = updated.(*model)
	if command == nil {
		t.Fatalf("expected a timer command after the MCP result")
	}
	ready := ansi.Strip(current.mcpStatusView(current.width))
	for _, want := range []string{
		"MCP 2 servers · 20 tools",
		"MCP unavailable: github（connect server: connection refused）",
	} {
		if !strings.Contains(ready, want) {
			t.Fatalf("status = %q, want %q", ready, want)
		}
	}

	// 全部失败：仍然有可见提示，且不显示 0 就绪行。
	updated, _ = current.Update(mcpLoadedMessage{result: MCPLoadResult{
		Failures: []string{"worker（not found）"},
	}})
	current = updated.(*model)
	failed := ansi.Strip(current.mcpStatusView(current.width))
	if !strings.Contains(failed, "MCP unavailable: worker（not found）") {
		t.Fatalf("status = %q, want failure line", failed)
	}
	if strings.Contains(failed, "MCP 0 servers") {
		t.Fatalf("status = %q, want no ready line", failed)
	}

	// 定时器到点：整块让位。
	updated, _ = current.Update(mcpStatusExpiredMessage{})
	current = updated.(*model)
	if status := current.mcpStatusView(current.width); status != "" {
		t.Fatalf("status = %q, want hidden after expiry", status)
	}
}

// TestMCPStatusHidesAfterFirstMessage 验证发出首条消息会让 MCP 状态立即让位。
//
// 与上面的生命周期分开：这里要驱动真实的提交路径（草稿、光标、submit），
// 触发源和定时器不同，合并进同一段会让「谁隐藏了状态」失去区分度。
func TestMCPStatusHidesAfterFirstMessage(t *testing.T) {
	current := testModel(t)
	current.mcpReadyServers = 1
	current.mcpTools = 25
	current.composer.SetValue("开始干活")
	current.composer.CursorEnd()

	if status := current.mcpStatusView(current.width); status == "" {
		t.Fatalf("status must be visible before the first message")
	}

	current.submit()
	if status := current.mcpStatusView(current.width); status != "" {
		t.Fatalf("status = %q, want hidden after the first message", status)
	}
}
