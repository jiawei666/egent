package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestMarkdownTableRendersAlignedOuterBorder 验证表格具有完整外框、表头分隔线，
// 且所有行保持同一显示宽度。
func TestMarkdownTableRendersAlignedOuterBorder(t *testing.T) {
	forceTrueColor(t)
	source := strings.Join([]string{
		"| 章节 | 内容 |",
		"| --- | --- |",
		"| 终端界面 | 支持鼠标拖选与 `edit` |",
		"| 当前边界 | 新会话不恢复历史 |",
	}, "\n")

	rendered := newMarkdownRenderer(60, newTheme()).render(source)
	plain := ansi.Strip(rendered)
	lines := strings.Split(plain, "\n")
	top := -1
	bottom := -1
	for index, line := range lines {
		if strings.HasPrefix(line, "╭") {
			top = index
		}
		if strings.HasPrefix(line, "╰") {
			bottom = index
		}
	}
	if top < 0 || bottom <= top {
		t.Fatalf("rendered table does not have an outer border:\n%s", plain)
	}
	if !strings.Contains(lines[top], "┬") || !strings.HasSuffix(lines[top], "╮") {
		t.Fatalf("table top border = %q, want column junction and rounded corner", lines[top])
	}
	if !strings.HasSuffix(lines[bottom], "╯") || !strings.Contains(lines[bottom], "┴") {
		t.Fatalf("table bottom border = %q, want column junction and rounded corner", lines[bottom])
	}

	tableLines := lines[top : bottom+1]
	width := ansi.StringWidth(tableLines[0])
	for index, line := range tableLines {
		if got := ansi.StringWidth(line); got != width {
			t.Fatalf(
				"table line %d width = %d, want %d: %q",
				index,
				got,
				width,
				line,
			)
		}
	}
	header := tableLines[1]
	if !strings.HasPrefix(header, "│") || !strings.HasSuffix(header, "│") {
		t.Fatalf("table header = %q, want left and right borders", header)
	}
	separator := tableLines[2]
	if !strings.HasPrefix(separator, "├") ||
		!strings.HasSuffix(separator, "┤") ||
		!strings.Contains(separator, "┼") {
		t.Fatalf("table separator = %q, want header divider junctions", separator)
	}
	separators := 0
	for _, line := range tableLines {
		if strings.HasPrefix(line, "├") {
			separators++
		}
	}
	if separators != 2 {
		t.Fatalf("table separators = %d, want header plus one row separator:\n%s", separators, plain)
	}
	if !strings.Contains(plain, "支持鼠标拖选与") || !strings.Contains(plain, "edit") {
		t.Fatalf("rendered table lost inline code content:\n%s", plain)
	}
}

// TestMarkdownTableHeaderUsesHeaderStyle 验证表头使用加粗的强调样式。
func TestMarkdownTableHeaderUsesHeaderStyle(t *testing.T) {
	forceTrueColor(t)
	uiTheme := newTheme()
	source := strings.Join([]string{
		"| 章节 | 内容 |",
		"| --- | --- |",
		"| A | B |",
	}, "\n")

	rendered := newMarkdownRenderer(60, uiTheme).render(source)
	headerStyle := lastSGRBefore(uiTheme.tableHeader.Render("x"), "x")
	if headerStyle == "" {
		t.Fatal("table header style is empty")
	}
	if !strings.Contains(rendered, headerStyle) {
		t.Fatalf(
			"rendered table does not use the header style %q:\n%q",
			headerStyle,
			rendered,
		)
	}
}

// TestMarkdownTablesAllRenderBorders 验证一篇回复中的多个表格都会被补框。
func TestMarkdownTablesAllRenderBorders(t *testing.T) {
	table := strings.Join([]string{
		"| 名称 | 说明 |",
		"| --- | --- |",
		"| A | first |",
	}, "\n")
	source := table + "\n\n中间正文\n\n" + table

	rendered := newMarkdownRenderer(50, newTheme()).render(source)
	plain := ansi.Strip(rendered)
	if count := strings.Count(plain, "╭"); count != 2 {
		t.Fatalf("table top border count = %d, want 2:\n%s", count, plain)
	}
	if count := strings.Count(plain, "╰"); count != 2 {
		t.Fatalf("table bottom border count = %d, want 2:\n%s", count, plain)
	}
	if !strings.Contains(plain, "中间正文") {
		t.Fatalf("rendered content lost paragraph between tables:\n%s", plain)
	}
}

// TestMarkdownTableWrapsAndKeepsColumnsAligned 验证窄终端上表格按列宽折行，
// 所有行的列分隔线仍在同一显示列，且单元格内容不被截断。
func TestMarkdownTableWrapsAndKeepsColumnsAligned(t *testing.T) {
	forceTrueColor(t)
	source := strings.Join([]string{
		"| 方案 | 何时转成正常样式 | 代价 |",
		"| --- | --- | --- |",
		"| A. 只等 ack | 收到 `actionDoneMessage` 成功 | 改动小，但确认是毫秒级，样式基本一闪而过 |",
		"| B. 等真正消费 | 收到当前轮次的下一个 `step_started` | 纯 TUI 改动，最长要等一个工具批次 |",
	}, "\n")

	rendered := newMarkdownRenderer(56, newTheme()).render(source)
	plain := ansi.Strip(rendered)
	lines := strings.Split(plain, "\n")
	top, bottom := -1, -1
	for index, line := range lines {
		if strings.HasPrefix(line, "╭") {
			top = index
		}
		if strings.HasPrefix(line, "╰") {
			bottom = index
		}
	}
	if top < 0 || bottom <= top {
		t.Fatalf("rendered table has no outer border:\n%s", plain)
	}

	table := lines[top : bottom+1]
	width := ansi.StringWidth(table[0])
	columns := separatorColumns(table[1])
	for index, line := range table {
		if got := ansi.StringWidth(line); got != width {
			t.Fatalf("table line %d width = %d, want %d: %q", index, got, width, line)
		}
		if index == 0 || index == len(table)-1 || strings.HasPrefix(line, "├") {
			continue
		}
		if got := separatorColumns(line); !equalInts(got, columns) {
			t.Fatalf(
				"table line %d separators = %v, want %v: %q",
				index, got, columns, line,
			)
		}
	}

	joined := strings.Join(table, "")
	for _, fragment := range []string{"方案", "何时转成正常样式", "代价", "工具批次", "一闪而过"} {
		if !strings.Contains(joined, fragment) {
			t.Fatalf("wrapped table lost %q:\n%s", fragment, plain)
		}
	}
}

// TestMarkdownTableCellLinesKeepsContent 验证折行不丢字、不超宽。
func TestMarkdownTableCellLinesKeepsContent(t *testing.T) {
	tests := []struct {
		// name 是子测试名称。
		name string
		// value 是单元格内容。
		value string
		// width 是列宽。
		width int
	}{
		{"long token", "actionDoneMessage 成功", 17},
		{"chinese sentence", "改动小但确认是毫秒级样式基本一闪而过", 12},
		{"mixed", "纯 TUI 改动，最长要等一个工具批次", 9},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lines := markdownTableCellLines(test.value, test.width)
			if len(lines) < 2 {
				t.Fatalf("lines = %#v, want the content wrapped", lines)
			}
			for index, line := range lines {
				if width := ansi.StringWidth(line); width > test.width {
					t.Fatalf("line %d width = %d, want at most %d: %q",
						index, width, test.width, line)
				}
			}
			joined := strings.NewReplacer(" ", "").Replace(strings.Join(lines, ""))
			want := strings.NewReplacer(" ", "").Replace(test.value)
			if joined != want {
				t.Fatalf("wrapped content = %q, want %q", joined, want)
			}
		})
	}
}

// TestMarkdownTableKeepsSingleLineWhenWide 验证宽度足够时表格仍按单行渲染。
func TestMarkdownTableKeepsSingleLineWhenWide(t *testing.T) {
	forceTrueColor(t)
	source := strings.Join([]string{
		"| 名称 | 说明 |",
		"| --- | --- |",
		"| A | first |",
	}, "\n")

	plain := ansi.Strip(newMarkdownRenderer(120, newTheme()).render(source))
	rows := 0
	for _, line := range strings.Split(plain, "\n") {
		if strings.HasPrefix(line, "│") {
			rows++
		}
	}
	if rows != 2 {
		t.Fatalf("table rows = %d, want header plus one body row:\n%s", rows, plain)
	}
}

// TestMarkdownTableInsideCodeFenceIsUntouched 验证代码块里的表格写法不被重排。
func TestMarkdownTableInsideCodeFenceIsUntouched(t *testing.T) {
	forceTrueColor(t)
	source := strings.Join([]string{
		"```",
		"| a | b |",
		"| --- | --- |",
		"| 1 | 2 |",
		"```",
	}, "\n")

	plain := ansi.Strip(newMarkdownRenderer(30, newTheme()).render(source))
	if strings.Contains(plain, "╭") {
		t.Fatalf("fenced code block was rendered as a table:\n%s", plain)
	}
}

// separatorColumns 返回一行中列分隔符的显示列位置。
func separatorColumns(line string) []int {
	positions := make([]int, 0, 4)
	column := 0
	for _, current := range line {
		switch current {
		case '│', '┬', '┼', '┴':
			positions = append(positions, column)
		}
		column += ansi.StringWidth(string(current))
	}
	return positions
}

// equalInts 报告两个整数切片是否相等。
func equalInts(left []int, right []int) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
