package tui

import (
	"strings"
	"testing"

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
