package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// TestWelcomeLogoAdaptsToWidth 验证欢迎页在宽、中、窄终端下都能完整显示。
func TestWelcomeLogoAdaptsToWidth(t *testing.T) {
	current := testModel(t)

	wide := ansi.Strip(current.welcomeView(80))
	if !strings.Contains(wide, welcomeWideLogo[0]) {
		t.Fatalf("wide welcome = %q, want six-line wordmark", wide)
	}
	if full := ansi.Strip(current.View()); !strings.Contains(full, welcomeWideLogo[0]) {
		t.Fatalf("full view = %q, want welcome wordmark", full)
	}
	if strings.Contains(wide, current.workingDirectory) {
		t.Fatalf("wide welcome = %q, want directory moved to footer", wide)
	}
	t.Logf("wide welcome:\n%s", wide)
	assertWelcomeWidth(t, wide, 80)

	compact := ansi.Strip(current.welcomeView(40))
	if !strings.Contains(compact, welcomeCompactLogo[1]) {
		t.Fatalf("compact welcome = %q, want compact mark", compact)
	}
	if strings.Contains(compact, welcomeWideLogo[0]) {
		t.Fatalf("compact welcome = %q, want wide wordmark hidden", compact)
	}
	assertWelcomeWidth(t, compact, 40)

	narrow := ansi.Strip(current.welcomeView(18))
	if !strings.Contains(narrow, "egent") {
		t.Fatalf("narrow welcome = %q, want plain wordmark", narrow)
	}
	assertWelcomeWidth(t, narrow, 18)
}

// TestWelcomeShortcutBoxIsCentered 验证快捷键方框按内容宽度居中展示。
//
// 方框不再铺满输入卡片：宽度取内容自然宽度，左右留白相等，居中排在页面
// 中间；终端太窄时退回居中的单行提示。
func TestWelcomeShortcutBoxIsCentered(t *testing.T) {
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

// TestWelcomeShowsShortcutBox 验证欢迎页用方框列出按键操作。
func TestWelcomeShowsShortcutBox(t *testing.T) {
	current := testModel(t)

	wide := ansi.Strip(current.welcomeView(80))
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
		if !strings.Contains(wide, want) {
			t.Fatalf("wide welcome = %q, want %q", wide, want)
		}
	}
	assertWelcomeWidth(t, wide, 80)

	// 窄终端放不下方框时退回单行快捷键提示，不留下被截断的边框。
	narrow := ansi.Strip(current.welcomeView(24))
	if !strings.Contains(narrow, "Tab switch sessions") {
		t.Fatalf("narrow welcome = %q, want single-line hint", narrow)
	}
	if strings.Contains(narrow, "╭") {
		t.Fatalf("narrow welcome = %q, want no truncated box", narrow)
	}
	assertWelcomeWidth(t, narrow, 24)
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

// TestMCPStatusShowsLoading 验证加载期间输入框上方显示加载提示。
func TestMCPStatusShowsLoading(t *testing.T) {
	current := testModel(t)
	current.mcpLoading = true

	status := ansi.Strip(current.mcpStatusView(current.width))
	if !strings.Contains(status, textMCPStatusLoading) {
		t.Fatalf("status = %q, want the loading hint", status)
	}
	if strings.Contains(status, textMCPStatusFailure) {
		t.Fatalf("status = %q, want no failure lines while loading", status)
	}
}

// TestMCPStatusShowsResult 验证加载完成后展示就绪数量和失败清单。
func TestMCPStatusShowsResult(t *testing.T) {
	current := testModel(t)
	current.mcpReadyServers = 2
	current.mcpTools = 20
	current.mcpFailures = []string{"github（connect server: connection refused）"}

	status := ansi.Strip(current.mcpStatusView(current.width))
	for _, want := range []string{
		"MCP 2 servers · 20 tools",
		"MCP unavailable: github（connect server: connection refused）",
	} {
		if !strings.Contains(status, want) {
			t.Fatalf("status = %q, want %q", status, want)
		}
	}
}

// TestMCPStatusShowsOnlyFailures 验证全部失败时仍然有可见提示。
func TestMCPStatusShowsOnlyFailures(t *testing.T) {
	current := testModel(t)
	current.mcpFailures = []string{"worker（not found）"}

	status := ansi.Strip(current.mcpStatusView(current.width))
	if strings.Contains(status, "MCP 0 servers") {
		t.Fatalf("status = %q, want no ready line", status)
	}
	if !strings.Contains(status, "MCP unavailable: worker（not found）") {
		t.Fatalf("status = %q, want failure line", status)
	}
}

// TestMCPStatusHiddenWhenEmpty 验证没有 MCP 配置时不占位。
func TestMCPStatusHiddenWhenEmpty(t *testing.T) {
	current := testModel(t)
	if status := current.mcpStatusView(current.width); status != "" {
		t.Fatalf("status = %q, want empty", status)
	}
}

// TestMCPStatusHiddenAfterTimeout 验证启动状态到时间后自动消失。
func TestMCPStatusHiddenAfterTimeout(t *testing.T) {
	current := testModel(t)
	current.mcpReadyServers = 1
	current.mcpTools = 25

	if status := current.mcpStatusView(current.width); status == "" {
		t.Fatalf("status must be visible before the timer fires")
	}

	updated, _ := current.Update(mcpStatusExpiredMessage{})
	current = updated.(*model)
	if status := current.mcpStatusView(current.width); status != "" {
		t.Fatalf("status = %q, want hidden after expiry", status)
	}
}

// TestMCPLoadedSchedulesExpiry 验证加载结果送达后会安排自动隐藏。
func TestMCPLoadedSchedulesExpiry(t *testing.T) {
	current := testModel(t)
	current.mcpLoading = true

	updated, command := current.Update(mcpLoadedMessage{result: MCPLoadResult{
		ReadyServers: 1,
		Tools:        25,
	}})
	current = updated.(*model)
	if command == nil {
		t.Fatalf("expected a timer command after the MCP result")
	}
	if current.mcpStatusView(current.width) == "" {
		t.Fatalf("status must stay visible until the timer fires")
	}
}

// TestMCPStatusHiddenAfterFirstMessage 验证发出首条消息后立即隐藏启动状态。
func TestMCPStatusHiddenAfterFirstMessage(t *testing.T) {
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
