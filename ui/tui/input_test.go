package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// TestNormalizeTerminalInput 验证终端按键序列的归一化：
// Home/End 变体转成 Bubble Tea 认识的写法，插入换行的按键转成一段粘贴。
func TestNormalizeTerminalInput(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		output  string
		partial string
	}{
		{
			name:   "ss3 home",
			input:  "\x1bOH",
			output: "\x1b[H",
		},
		{
			name:   "ss3 end",
			input:  "\x1bOF",
			output: "\x1b[F",
		},
		{
			name:   "explicit xterm home",
			input:  "\x1b[1;1H",
			output: "\x1b[H",
		},
		{
			name:   "explicit xterm end",
			input:  "\x1b[1;1F",
			output: "\x1b[F",
		},
		{
			name:    "split ss3 prefix",
			input:   "\x1bO",
			partial: "\x1bO",
		},
		{
			name:   "mixed input",
			input:  "a\x1bOHb\x1bOFc",
			output: "a\x1b[Hb\x1b[Fc",
		},
		{
			name:   "alt enter",
			input:  "\x1b\r",
			output: pastedNewlineSequence,
		},
		{
			name:   "kitty shift enter",
			input:  "\x1b[13;2u",
			output: pastedNewlineSequence,
		},
		{
			name:   "xterm shift enter",
			input:  "\x1b[27;2;13~",
			output: pastedNewlineSequence,
		},
		{
			name:    "split kitty shift enter",
			input:   "\x1b[13;",
			partial: "\x1b[13;",
		},
		{
			name:   "focused text stays intact",
			input:  "hello",
			output: "hello",
		},
		{
			name:   "plain enter is not rewritten",
			input:  "\r",
			output: "\r",
		},
		{
			name:   "single esc is not held back",
			input:  "\x1b",
			output: "\x1b",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output, partial := normalizeTerminalInput([]byte(test.input))
			if string(output) != test.output {
				t.Fatalf("output = %q, want %q", output, test.output)
			}
			if string(partial) != test.partial {
				t.Fatalf("partial = %q, want %q", partial, test.partial)
			}
		})
	}
}

// TestNewlineKeysInsertLineWithoutSending 验证换行键只在草稿里插入一行，
// 不会把草稿提交出去。
func TestNewlineKeysInsertLineWithoutSending(t *testing.T) {
	cases := []struct {
		name  string
		input tea.KeyMsg
	}{
		{
			name: "pasted newline",
			// 终端里的 Shift/Alt+Enter 由输入源改写成一段只含换行的粘贴。
			input: tea.KeyMsg{
				Type:  tea.KeyRunes,
				Paste: true,
				Runes: []rune("\n"),
			},
		},
		{
			name:  "alt enter",
			input: tea.KeyMsg{Type: tea.KeyEnter, Alt: true},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			current := testModel(t)
			current.composer.SetValue("第一行")
			current.Update(test.input)
			if got, want := current.composer.Value(), "第一行\n"; got != want {
				t.Fatalf("draft = %q, want %q", got, want)
			}
			if current.running || current.starting || current.queuedCount != 0 {
				t.Fatalf(
					"draft submitted: running=%v starting=%v queued=%d",
					current.running, current.starting, current.queuedCount,
				)
			}
		})
	}
}

// TestPastedNewlineDoesNotSubmit 验证分段写入的粘贴里那些换行不会触发发送。
//
// 终端把多行文本分段写进来时段间就是换行：第一个换行后紧跟文字，说明它是
// 粘贴里的换行；这之后的一小段时间里再来换行，也仍然按粘贴内容处理，整段
// 文本留在输入框里等用户自己发送。
func TestPastedNewlineDoesNotSubmit(t *testing.T) {
	current := testModel(t)

	// 用户按 Enter，但还没到期就有文字进来：这个换行属于粘贴。
	current.composer.SetValue("第一行")
	current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	seq := current.submitSeq
	current.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("第二行")})
	if current.composer.Value() != "第一行\n第二行" {
		t.Fatalf("draft = %q, want a newline kept", current.composer.Value())
	}
	// 上一次的到期消息必须失效，否则会把草稿发出去。
	current.Update(deferredSubmitMessage{seq: seq})
	if current.running || current.queuedCount != 0 {
		t.Fatalf("stale deferred submit sent the draft")
	}

	// 粘贴以单独的换行收尾：仍按换行处理，不发。
	current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current.Update(deferredSubmitMessage{seq: current.submitSeq})
	if current.running || current.queuedCount != 0 {
		t.Fatalf("trailing paste newline sent the draft")
	}
	if got := current.composer.Value(); got != "第一行\n第二行\n" {
		t.Fatalf("draft = %q, want the trailing newline kept", got)
	}
}

// TestEnterStillSendsAfterTyping 验证打字后按 Enter 仍然是发送。
func TestEnterStillSendsAfterTyping(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("go test ./ui/tui")

	command := pressEnter(current)
	if command == nil {
		t.Fatalf("enter did not submit the draft")
	}
	if current.composer.Value() != "" {
		t.Fatalf("draft = %q after submit, want it cleared", current.composer.Value())
	}
}

// TestEnterSendsOncePasteSettles 验证粘贴结束后再按 Enter 仍然正常发送。
//
// 粘贴记忆只覆盖一小段时间：超过之后 Enter 就是发送，不能一直把草稿留在
// 输入框里。
func TestEnterSendsOncePasteSettles(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("第一行\n第二行")
	current.composer.CursorEnd()
	// 粘贴刚结束：窗口已过。
	current.pasteStreamUntil = time.Now().Add(-time.Second)

	command := pressEnter(current)
	if command == nil {
		t.Fatalf("enter did not submit after the paste settled")
	}
	if current.composer.Value() != "" {
		t.Fatalf("draft = %q, want it cleared", current.composer.Value())
	}
}
