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

// TestWelcomeRemainsAboveMessages 验证欢迎块不会在首条消息后消失。
func TestWelcomeRemainsAboveMessages(t *testing.T) {
	current := testModel(t)
	current.addUserBlock("first request", "")

	transcript := ansi.Strip(current.transcriptView())
	welcomeIndex := strings.Index(transcript, "A coding agent in your terminal")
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

// TestWelcomeShowsMCPStatus 验证欢迎页展示 MCP 加载结果。
func TestWelcomeShowsMCPStatus(t *testing.T) {
	current := testModel(t)
	current.mcpReadyServers = 2
	current.mcpTools = 20
	current.mcpFailures = []string{"github（connect server: connection refused）"}

	view := ansi.Strip(current.welcomeView(current.width))
	for _, want := range []string{
		"MCP 2 个服务器 · 20 个工具",
		"MCP 未连接：github（connect server: connection refused）",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("welcome view = %q, want %q", view, want)
		}
	}
}

// TestWelcomeShowsOnlyFailures 验证全部服务器失败时仍然有可见提示。
func TestWelcomeShowsOnlyFailures(t *testing.T) {
	current := testModel(t)
	current.mcpFailures = []string{"worker（not found）"}

	view := ansi.Strip(current.welcomeView(current.width))
	if strings.Contains(view, "MCP 0 个服务器") {
		t.Fatalf("welcome view = %q, want no ready line", view)
	}
	if !strings.Contains(view, "MCP 未连接：worker（not found）") {
		t.Fatalf("welcome view = %q, want failure line", view)
	}
}

// TestWelcomeHidesMCPStatusWhenEmpty 验证没有 MCP 配置时欢迎页不出现 MCP 行。
func TestWelcomeHidesMCPStatusWhenEmpty(t *testing.T) {
	current := testModel(t)
	if view := ansi.Strip(current.welcomeView(current.width)); strings.Contains(view, "MCP") {
		t.Fatalf("welcome view = %q, want no MCP line", view)
	}
}
