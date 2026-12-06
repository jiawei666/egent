package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// TestToolBlockInsets 验证工具结果正文比调用行左右各多缩进一格。
//
// 结果正文内缩成独立一块，右边界比调用行再收一格，用户扫读时不会把结果
// 和调用行看成一整行。
func TestToolBlockInsets(t *testing.T) {
	t.Parallel()

	const width = 96
	// 用单列字符测宽度：宽字符截断时可能剩一列放不下，行宽会少一列。
	longLine := strings.Repeat("ok  github.com/jiawei666/egent/agent  0.42s | ", 20)
	tests := []struct {
		// name 是场景名称。
		name string
		// group 是渲染时使用的批次上下文。
		group toolGroupInfo
		// rowInset 是工具行左侧期望的空白列数。
		rowInset int
		// bodyInset 是结果正文左侧期望的空白列数。
		bodyInset int
	}{
		{name: "single", group: toolGroupSingle(), rowInset: textToolRowInset, bodyInset: textToolBodyInset},
		{
			name:      "grouped",
			group:     toolGroupInfo{size: 2, index: 1},
			rowInset:  textToolRowInset + len(textToolGroupIndent),
			bodyInset: textToolBodyInset + len(textToolGroupIndent),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			ui := testModel(t)
			ui.width = width
			now := time.Now()
			rendered := ui.renderToolBlock(&block{
				kind:          blockTool,
				turnID:        "turn-1",
				toolName:      "bash",
				toolArguments: []byte(`{"command":"go test ./agent"}`),
				toolResult:    &domain.ToolResult{Content: longLine},
				startedAt:     now.Add(-time.Second),
				finishedAt:    now,
			}, width, test.group)
			lines := strings.Split(rendered, "\n")
			if len(lines) < 2 {
				t.Fatalf("rendered %d lines, want a call row and a body row:\n%s", len(lines), rendered)
			}

			row := ansi.Strip(lines[0])
			if got := leadingSpaces(row); got != test.rowInset {
				t.Errorf("tool row indent = %d, want %d: %q", got, test.rowInset, row)
			}
			if got, want := ansi.StringWidth(row), width-textToolRowInset; got != want {
				t.Errorf("tool row width = %d, want %d (%d columns of right margin): %q",
					got, want, width-got, row)
			}

			body := ansi.Strip(lines[1])
			if got := leadingSpaces(body); got != test.bodyInset {
				t.Errorf("tool body indent = %d, want %d: %q", got, test.bodyInset, body)
			}
			if got, want := ansi.StringWidth(body), width-textToolBodyInset; got != want {
				t.Errorf("tool body width = %d, want %d (%d columns of right margin): %q",
					got, want, width-got, body)
			}
		})
	}
}

// leadingSpaces 返回一行开头的空格数。
func leadingSpaces(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}
