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
