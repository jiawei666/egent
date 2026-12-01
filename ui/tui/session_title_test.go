package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// TestSessionTitleFromInputFoldsAndFallsBack 验证首轮输入折叠为单行，
// 空白输入沿用兜底标题。
func TestSessionTitleFromInputFoldsAndFallsBack(t *testing.T) {
	tests := []struct {
		// name 是子测试名称。
		name string
		// input 是首轮用户输入。
		input string
		// want 是期望的会话标题。
		want string
	}{
		{
			name:  "blank input falls back",
			input: "  \n\t ",
			want:  "New session",
		},
		{
			name:  "plain input",
			input: "fix login bug",
			want:  "fix login bug",
		},
		{
			name:  "multiline input folds into one line",
			input: "fix login bug\n\n  in proxy ",
			want:  "fix login bug in proxy",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := sessionTitleFromInput("New session", test.input); got != test.want {
				t.Fatalf("sessionTitleFromInput(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

// TestSessionTitleFromInputTruncatesLongInput 验证超长标题按显示宽度截断，
// 中英文都不会超出上限。
func TestSessionTitleFromInputTruncatesLongInput(t *testing.T) {
	tests := []struct {
		// name 是子测试名称。
		name string
		// input 是首轮用户输入。
		input string
	}{
		{
			name:  "wide characters",
			input: strings.Repeat("长标题", 20),
		},
		{
			name:  "narrow characters",
			input: strings.Repeat("abc", 40),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := sessionTitleFromInput("New session", test.input)
			if width := ansi.StringWidth(got); width > sessionTitleMaxWidth {
				t.Fatalf("title width = %d, want at most %d", width, sessionTitleMaxWidth)
			}
			if !strings.HasSuffix(got, "…") {
				t.Fatalf("title = %q, want ellipsis suffix", got)
			}
			if !strings.HasPrefix(test.input, strings.TrimSuffix(got, "…")) {
				t.Fatalf("title = %q, want prefix of original input", got)
			}
		})
	}
}

// TestSessionTitleFromInputKeepsBoundary 验证刚好达到上限的标题不加省略号。
func TestSessionTitleFromInputKeepsBoundary(t *testing.T) {
	boundary := strings.Repeat("a", sessionTitleMaxWidth)
	if got := sessionTitleFromInput("New session", boundary); got != boundary {
		t.Fatalf("title = %q, want unchanged boundary title", got)
	}
}

// TestFirstSubmitUsesInputAsSessionTitle 验证懒创建会话时用首轮输入当标题。
func TestFirstSubmitUsesInputAsSessionTitle(t *testing.T) {
	manager := runtime.NewManager()
	client := &slashTestClient{manager: manager}
	current := newModel(
		context.Background(),
		client,
		domain.Session{},
		nil,
		Options{
			AgentName:        "main",
			SessionTitle:     "New session",
			ModelName:        "test-model",
			ContextWindow:    128_000,
			WorkingDirectory: "/tmp/egent-test",
		},
	)
	current.width = 96
	current.height = 32
	current.ready = true
	current.composer.Focus()
	current.relayout()
	t.Cleanup(current.close)

	input := "帮我修一下登录接口的并发问题"
	current.composer.SetValue(input)
	current.composer.CursorEnd()
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("first submit returned nil command")
	}

	rawMessage := command()
	message, ok := rawMessage.(sessionReadyMessage)
	if !ok {
		t.Fatalf("first submit command returned %T, want sessionReadyMessage", rawMessage)
	}
	if message.err != nil {
		t.Fatalf("first submit command error = %v", message.err)
	}
	if len(client.createdSessions) != 1 {
		t.Fatalf("created sessions = %d, want 1", len(client.createdSessions))
	}
	if title := client.createdSessions[0].Title; title != input {
		t.Fatalf("create session title = %q, want first input %q", title, input)
	}
	if title := message.session.Title; title != input {
		t.Fatalf("created session title = %q, want first input %q", title, input)
	}
}
