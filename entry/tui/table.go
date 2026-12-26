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

// tableMinColumnWidth 是折行重排时允许的最小列内容宽度。
const tableMinColumnWidth = 3

// markdownTableBlock 是源 Markdown 中的一个表格。
type markdownTableBlock struct {
	// header 是表头单元格。
	header []string
	// rows 是正文单元格，每行长度与表头一致。
	rows [][]string
}

// parseMarkdownTableBlock 解析表头、对齐分隔行和正文行。
//
// 只用于宽度不足时的重排，单元格内的内联标记会退化为纯文本。
func parseMarkdownTableBlock(lines []string) (markdownTableBlock, bool) {
	if len(lines) < 2 || !isMarkdownTableAligns(lines[1]) {
		return markdownTableBlock{}, false
	}
	header := splitMarkdownTableCell(lines[0])
	if len(header) == 0 {
		return markdownTableBlock{}, false
	}
	block := markdownTableBlock{header: header}
	for _, line := range lines[2:] {
		row := make([]string, len(header))
		copy(row, splitMarkdownTableCell(line))
		block.rows = append(block.rows, row)
	}
	return block, true
}

// isMarkdownTableStart 判断某一行是否是表格起始行，即下一行是对齐分隔行。
func isMarkdownTableStart(lines []string, index int) bool {
	if index+1 >= len(lines) || !strings.Contains(lines[index], "|") {
		return false
	}
	return isMarkdownTableAligns(lines[index+1])
}

// isMarkdownTableAligns 判断一行是否是表头对齐分隔行。
func isMarkdownTableAligns(line string) bool {
	if !strings.Contains(line, "|") {
		return false
	}
	for _, cell := range splitMarkdownTableCell(line) {
		trimmed := strings.TrimSpace(cell)
		if trimmed == "" || strings.Trim(trimmed, ":-") != "" {
			return false
		}
	}
	return true
}

// splitMarkdownTableCell 按竖线拆分单元格，并还原转义的竖线。
func splitMarkdownTableCell(line string) []string {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "|"), "|")
	cells := make([]string, 0, 4)
	var current strings.Builder
	for index := 0; index < len(trimmed); index++ {
		switch {
		case trimmed[index] == '\\' && index+1 < len(trimmed) && trimmed[index+1] == '|':
			current.WriteByte('|')
			index++
		case trimmed[index] == '|':
			cells = append(cells, strings.TrimSpace(current.String()))
			current.Reset()
		default:
			current.WriteByte(trimmed[index])
		}
	}
	return append(cells, strings.TrimSpace(current.String()))
}

// markdownTablePlainWidth 返回表格按自然宽度单行渲染所需的总宽度。
func markdownTablePlainWidth(block markdownTableBlock) int {
	width := len(block.header) + 1
	for column := range block.header {
		widest := ansi.StringWidth(cellPlainText(block.header[column]))
		for _, row := range block.rows {
			widest = max(widest, ansi.StringWidth(cellPlainText(row[column])))
		}
		width += widest + 2
	}
	return width
}

// cellPlainText 去掉单元格里的粗体和行内代码标记。
func cellPlainText(value string) string {
	value = strings.ReplaceAll(value, "**", "")
	return strings.ReplaceAll(value, "`", "")
}

// markdownTableCellLines 把单元格折成不超宽的若干行，优先在空格处断开。
func markdownTableCellLines(value string, width int) []string {
	width = max(1, width)
	runes := []rune(value)
	lines := make([]string, 0, 2)
	for start := 0; start < len(runes); {
		used := 0
		end := start
		lastSpace := -1
		for end < len(runes) {
			cellWidth := ansi.StringWidth(string(runes[end]))
			if used+cellWidth > width {
				break
			}
			used += cellWidth
			if runes[end] == ' ' {
				lastSpace = end
			}
			end++
		}
		switch {
		case end >= len(runes):
			lines = append(lines, strings.TrimRight(string(runes[start:]), " "))
			start = len(runes)
		case lastSpace > start:
			lines = append(lines, strings.TrimRight(string(runes[start:lastSpace]), " "))
			start = lastSpace + 1
		case end > start:
			lines = append(lines, string(runes[start:end]))
			start = end
		default:
			lines = append(lines, string(runes[start]))
			start++
		}
	}
	return lines
}

// renderNarrowMarkdownTable 在终端放不下自然宽度时按列宽折行重排表格。
func renderNarrowMarkdownTable(
	block markdownTableBlock,
	width int,
	uiTheme theme,
) []string {
	columns := len(block.header)
	available := max(columns*tableMinColumnWidth, width-(columns+1)-columns*2)
	widths := markdownTableCellWidths(block, available)

	contentWidth := columns - 1
	junctions := make([]int, 0, columns-1)
	position := 0
	for column, columnWidth := range widths {
		contentWidth += columnWidth + 2
		if column < columns-1 {
			position += columnWidth + 2
			junctions = append(junctions, position)
			position++
		}
	}

	border := uiTheme.faint
	output := []string{
		renderMarkdownTableBorder('╭', '┬', '╮', contentWidth, junctions, border),
	}
	output = append(output, renderNarrowTableRow(block.header, widths, true, uiTheme)...)
	output = append(output, renderMarkdownTableBorder(
		'├', '┼', '┤', contentWidth, junctions, border,
	))
	for index, row := range block.rows {
		output = append(output, renderNarrowTableRow(row, widths, false, uiTheme)...)
		if index < len(block.rows)-1 {
			output = append(output, renderMarkdownTableBorder(
				'├', '┼', '┤', contentWidth, junctions, border,
			))
		}
	}
	output = append(output, renderMarkdownTableBorder(
		'╰', '┴', '╯', contentWidth, junctions, border,
	))
	return output
}

// markdownTableCellWidths 分配列宽：先取自然宽度，再逐步压缩最宽的列。
func markdownTableCellWidths(block markdownTableBlock, available int) []int {
	widths := make([]int, len(block.header))
	for column := range widths {
		widest := ansi.StringWidth(cellPlainText(block.header[column]))
		for _, row := range block.rows {
			widest = max(widest, ansi.StringWidth(cellPlainText(row[column])))
		}
		widths[column] = max(tableMinColumnWidth, widest)
	}
	for {
		total := 0
		widest := 0
		for column, width := range widths {
			total += width
			if width > widths[widest] {
				widest = column
			}
		}
		if total <= available || widths[widest] <= tableMinColumnWidth {
			return widths
		}
		widths[widest]--
	}
}

// renderNarrowTableRow 渲染一行表格，各列按最长的折行结果补齐成多行。
func renderNarrowTableRow(
	cells []string,
	widths []int,
	isHeader bool,
	uiTheme theme,
) []string {
	wrapped := make([][]string, len(widths))
	height := 1
	for column, columnWidth := range widths {
		wrapped[column] = markdownTableCellLines(cellPlainText(cells[column]), columnWidth)
		height = max(height, len(wrapped[column]))
	}

	style := uiTheme.text
	if isHeader {
		style = uiTheme.tableHeader
	}
	border := uiTheme.faint
	lines := make([]string, 0, height)
	for line := 0; line < height; line++ {
		var builder strings.Builder
		builder.WriteString(border.Render("│"))
		for column, columnWidth := range widths {
			content := ""
			if line < len(wrapped[column]) {
				content = wrapped[column][line]
			}
			builder.WriteString(" ")
			builder.WriteString(style.Render(content))
			builder.WriteString(strings.Repeat(
				" ", max(0, columnWidth-ansi.StringWidth(content)),
			))
			builder.WriteString(" ")
			if column < len(widths)-1 {
				builder.WriteString(border.Render("│"))
			}
		}
		builder.WriteString(border.Render("│"))
		lines = append(lines, builder.String())
	}
	return lines
}
