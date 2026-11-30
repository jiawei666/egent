package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// markdownTable 记录渲染结果中一个表格块的行范围和列分隔位置。
type markdownTable struct {
	// start 是表头第一行的索引。
	start int
	// separator 是表头与正文之间的分隔线索引。
	separator int
	// end 是表格最后一行之后的索引。
	end int
	// width 是表格内容的显示宽度，不包含外框。
	width int
	// junctions 是列分隔线在内容中的显示列。
	junctions []int
}

// decorateMarkdownTables 为 Glamour 表格补齐外框和表头分隔线。
//
// Glamour 会主动关闭表格的上下左右外框，只保留列分隔和表头分隔。这里在
// 已经渲染好的 ANSI 文本上补框，避免重新渲染单元格而丢失行内代码样式。
func decorateMarkdownTables(value string, uiTheme theme) string {
	lines := strings.Split(value, "\n")
	tables := make([]markdownTable, 0, 1)
	for index, line := range lines {
		width, junctions, ok := parseMarkdownTableSeparator(line)
		if !ok {
			continue
		}
		start := index
		for start > 0 && isMarkdownTableRow(lines[start-1]) {
			start--
		}
		if start == index {
			continue
		}
		end := index + 1
		for end < len(lines) && isMarkdownTableRow(lines[end]) {
			end++
		}
		tables = append(tables, markdownTable{
			start:     start,
			separator: index,
			end:       end,
			width:     width,
			junctions: junctions,
		})
	}
	if len(tables) == 0 {
		return value
	}

	output := make([]string, 0, len(lines)+len(tables)*3)
	previous := 0
	for _, table := range tables {
		if table.start < previous {
			continue
		}
		output = append(output, lines[previous:table.start]...)
		output = append(
			output,
			renderMarkdownTable(
				lines[table.start:table.end],
				table.separator-table.start,
				table.width,
				table.junctions,
				uiTheme.faint,
				uiTheme.tableHeader,
			)...,
		)
		previous = table.end
	}
	output = append(output, lines[previous:]...)
	return strings.Join(output, "\n")
}

// parseMarkdownTableSeparator 识别 Glamour 表格的表头分隔线。
func parseMarkdownTableSeparator(line string) (int, []int, bool) {
	plain := strings.TrimRight(ansi.Strip(line), " ")
	if !strings.Contains(plain, "┼") {
		return 0, nil, false
	}
	junctions := make([]int, 0, 2)
	column := 0
	for _, current := range plain {
		switch current {
		case '─':
			column++
		case '┼':
			junctions = append(junctions, column)
			column++
		case ' ':
			column++
		default:
			return 0, nil, false
		}
	}
	if len(junctions) == 0 {
		return 0, nil, false
	}
	return column, junctions, true
}

// isMarkdownTableRow 判断一行是否属于带有列分隔的表格。
func isMarkdownTableRow(line string) bool {
	return strings.Contains(ansi.Strip(line), "│")
}

// renderMarkdownTable 为一个表格块补上外框和表头分隔线。
func renderMarkdownTable(
	lines []string,
	separator int,
	width int,
	junctions []int,
	borderStyle lipgloss.Style,
	headerStyle lipgloss.Style,
) []string {
	width = max(0, width)
	output := make([]string, 0, len(lines)+3)
	output = append(
		output,
		renderMarkdownTableBorder('╭', '┬', '╮', width, junctions, borderStyle),
	)
	for index, line := range lines {
		if index == separator {
			output = append(
				output,
				renderMarkdownTableBorder('├', '┼', '┤', width, junctions, borderStyle),
			)
			continue
		}
		if index < separator {
			output = append(
				output,
				renderMarkdownTableHeaderRow(line, width, headerStyle, borderStyle),
			)
			continue
		}
		output = append(output, renderMarkdownTableRow(line, width, borderStyle))
		// 正文行之间补横线，避免表格只剩外框和表头分隔线。
		if index > separator && index < len(lines)-1 {
			output = append(
				output,
				renderMarkdownTableBorder('├', '┼', '┤', width, junctions, borderStyle),
			)
		}
	}
	output = append(
		output,
		renderMarkdownTableBorder('╰', '┴', '╯', width, junctions, borderStyle),
	)
	return output
}

// renderMarkdownTableBorder 渲染带列交叉点的表格横线。
func renderMarkdownTableBorder(
	left rune,
	middle rune,
	right rune,
	width int,
	junctions []int,
	borderStyle lipgloss.Style,
) string {
	line := []rune(strings.Repeat("─", width))
	for _, junction := range junctions {
		if junction >= 0 && junction < len(line) {
			line[junction] = middle
		}
	}
	return borderStyle.Render(string(left) + string(line) + string(right))
}

// renderMarkdownTableHeaderRow 给表头补外框并使用强调样式。
func renderMarkdownTableHeaderRow(
	line string,
	width int,
	headerStyle lipgloss.Style,
	borderStyle lipgloss.Style,
) string {
	plain := ansi.Strip(line)
	plainWidth := ansi.StringWidth(plain)
	switch {
	case plainWidth > width:
		plain = ansi.Truncate(plain, width, "")
	case plainWidth < width:
		plain += strings.Repeat(" ", width-plainWidth)
	}
	cells := strings.Split(plain, "│")
	for index, cell := range cells {
		cells[index] = headerStyle.Render(cell)
	}
	return borderStyle.Render("│") +
		strings.Join(cells, borderStyle.Render("│")) +
		borderStyle.Render("│")
}

// renderMarkdownTableRow 给表格内容行补左右外框，并把列分隔线纳入边框色。
func renderMarkdownTableRow(
	line string,
	width int,
	borderStyle lipgloss.Style,
) string {
	line = strings.ReplaceAll(line, "│", borderStyle.Render("│"))
	lineWidth := ansi.StringWidth(line)
	switch {
	case lineWidth > width:
		line = ansi.Truncate(line, width, "")
	case lineWidth < width:
		line += strings.Repeat(" ", width-lineWidth)
	}
	return borderStyle.Render("│") + line + borderStyle.Render("│")
}
