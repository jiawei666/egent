package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// diffRowKind 标识统一 diff 中一行的类型。
type diffRowKind byte

const (
	// diffContextKind 表示未变化的上下文行。
	diffContextKind diffRowKind = ' '
	// diffAddedKind 表示新增行。
	diffAddedKind diffRowKind = '+'
	// diffRemovedKind 表示删除行。
	diffRemovedKind diffRowKind = '-'
)

// diffRow 是解析后的一行统一 diff。
type diffRow struct {
	// kind 是行类型。
	kind diffRowKind
	// oldLine 是原文件行号，零表示不适用。
	oldLine int
	// newLine 是新文件行号，零表示不适用。
	newLine int
	// text 是不带 diff 前缀的正文。
	text string
}

// diffHunkPattern 匹配统一 diff 的 hunk 标题。
var diffHunkPattern = regexp.MustCompile(
	`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`,
)

// parseUnifiedDiff 把统一 diff 解析成可渲染的行。
func parseUnifiedDiff(value string) []diffRow {
	lines := strings.Split(value, "\n")
	rows := make([]diffRow, 0, len(lines))
	oldLine := 0
	newLine := 0
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "@@"):
			matches := diffHunkPattern.FindStringSubmatch(line)
			if len(matches) != 3 {
				continue
			}
			oldLine, _ = strconv.Atoi(matches[1])
			newLine, _ = strconv.Atoi(matches[2])
		case strings.HasPrefix(line, "+++"),
			strings.HasPrefix(line, "---"),
			strings.HasPrefix(line, "diff --git"),
			strings.HasPrefix(line, "index "):
			continue
		case strings.HasPrefix(line, "+"):
			rows = append(rows, diffRow{
				kind:    diffAddedKind,
				newLine: newLine,
				text:    strings.TrimPrefix(line, "+"),
			})
			newLine++
		case strings.HasPrefix(line, "-"):
			rows = append(rows, diffRow{
				kind:    diffRemovedKind,
				oldLine: oldLine,
				text:    strings.TrimPrefix(line, "-"),
			})
			oldLine++
		case strings.HasPrefix(line, " "):
			rows = append(rows, diffRow{
				kind:    diffContextKind,
				oldLine: oldLine,
				newLine: newLine,
				text:    strings.TrimPrefix(line, " "),
			})
			oldLine++
			newLine++
		}
	}
	return rows
}

// renderFileChanges 渲染一组文件改动。
func (m *model) renderFileChanges(
	changes []domain.FileChange,
	width int,
	indent string,
) []string {
	perFile, total := m.diffPreviewLimits()
	lines := make([]string, 0, max(perFile, 4)+4)
	used := 0
	for index, change := range changes {
		remaining := perFile
		if total > 0 {
			remaining = min(perFile, total-used)
		}
		if len(changes) > 1 && total > 0 && remaining < 3 {
			lines = append(lines, indent+m.theme.faint.Render(fmt.Sprintf(
				textMoreFilesFormat, len(changes)-index,
			))+m.theme.faint.Render(m.expandHint()))
			break
		}
		if len(changes) > 1 {
			lines = append(lines, m.renderFileHeader(change, width, indent))
		}
		rendered, shown := m.renderFileChange(change, width, indent, remaining)
		lines = append(lines, rendered...)
		used += shown
	}
	return lines
}

// renderFileHeader 渲染多文件改动里的单个文件行。
func (m *model) renderFileHeader(
	change domain.FileChange,
	width int,
	indent string,
) string {
	stats := m.theme.statAdd.Render(fmt.Sprintf("+%d", change.AddedLines)) + " " +
		m.theme.statRemove.Render(fmt.Sprintf("−%d", change.RemovedLines))
	pathWidth := max(8, width-ansi.StringWidth(indent)-ansi.StringWidth(stats)-8)
	path := ansi.Truncate(change.Path, pathWidth, "…")
	return alignRight(indent+m.theme.tool.Render(path), stats, width)
}

// renderFileChange 渲染单个文件改动的 diff 预览。
func (m *model) renderFileChange(
	change domain.FileChange,
	width int,
	indent string,
	limit int,
) ([]string, int) {
	rows := parseUnifiedDiff(change.UnifiedDiff)
	if len(rows) == 0 {
		return nil, 0
	}
	gutter := diffGutterWidth(rows)
	preview := diffPreview{rows: rows}
	if limit > 0 {
		preview = selectDiffPreview(rows, limit)
	}

	lines := make([]string, 0, len(preview.rows)+2)
	if preview.leadingContext > 0 {
		lines = append(lines, indent+m.theme.faint.Render(fmt.Sprintf(
			textContextLinesFormat, preview.leadingContext,
		)))
	}
	oldNext, newNext := 0, 0
	started := false
	for _, row := range preview.rows {
		if started && diffRowGap(row, oldNext, newNext) {
			lines = append(lines, indent+m.theme.faint.Render("⋮"))
		}
		started = true
		oldNext, newNext = diffRowAdvance(row, oldNext, newNext)
		lines = append(lines, m.renderDiffRow(row, gutter, width, indent)...)
	}
	if preview.hidden > 0 {
		lines = append(lines, indent+m.theme.faint.Render(fmt.Sprintf(
			textMoreLinesFormat, preview.hidden,
		))+m.theme.faint.Render(m.expandHint()))
	}
	return lines, len(preview.rows)
}

// renderDiffRow 渲染一行 diff：行号不着色，色块从标记开始。
func (m *model) renderDiffRow(
	row diffRow,
	gutter int,
	width int,
	indent string,
) []string {
	number := row.newLine
	if number == 0 {
		number = row.oldLine
	}
	numberText := strings.Repeat(" ", gutter)
	if number > 0 {
		numberText = fmt.Sprintf("%*d", gutter, number)
	}

	marker := " "
	markerStyle := m.theme.faint
	textStyle := m.theme.diffContext
	paint := false
	switch row.kind {
	case diffAddedKind:
		marker = "+"
		background := m.theme.diffAdd.GetBackground()
		markerStyle = m.theme.success.Background(background).Bold(true)
		textStyle = m.theme.diffAdd
		paint = true
	case diffRemovedKind:
		marker = "−"
		background := m.theme.diffRemove.GetBackground()
		markerStyle = m.theme.error.Background(background).Bold(true)
		textStyle = m.theme.diffRemove
		paint = true
	}

	// 色块不铺到终端最右，留出右边距，和工具行的右对齐列形成同一条视觉边界。
	paintWidth := max(20, min(width, textMetaColumn)-diffRightGap)
	prefixWidth := ansi.StringWidth(indent) + gutter + 3
	available := max(1, paintWidth-prefixWidth)
	text := strings.ReplaceAll(ansi.Strip(row.text), "\t", "    ")
	wrapped := strings.Split(wrapPlain(text, available), "\n")
	lines := make([]string, 0, len(wrapped))
	continuation := indent + strings.Repeat(" ", gutter+3)
	for index, segment := range wrapped {
		padding := ""
		if paint {
			padding = strings.Repeat(" ", max(0, paintWidth-prefixWidth-ansi.StringWidth(segment)))
		}
		number := ""
		if index == 0 {
			number = m.theme.diffLineNumber.Render(numberText) + " "
		} else {
			number = strings.Repeat(" ", gutter+1)
		}
		if index == 0 {
			lines = append(lines, indent+number+markerStyle.Render(marker+" ")+
				textStyle.Render(segment+padding))
			continue
		}
		if paint {
			lines = append(lines, continuation+textStyle.Render(segment+padding))
			continue
		}
		lines = append(lines, continuation+textStyle.Render(segment))
	}
	return lines
}

// diffPreview 描述 diff 预览窗口以及被折叠的前后行数。
type diffPreview struct {
	// rows 是预览中实际显示的行。
	rows []diffRow
	// leadingContext 是窗口前被折叠的上下文行数。
	leadingContext int
	// hidden 是窗口后被折叠的行数。
	hidden int
}

// selectDiffPreview 从第一处变更开始选择预览窗口。
//
// 长 diff 开头的上下文行会被折叠成 "… N context lines"，避免预览只显示
// 接近空白的上下文行而看不到红绿变更行。
func selectDiffPreview(rows []diffRow, limit int) diffPreview {
	if limit <= 0 {
		return diffPreview{}
	}
	if len(rows) <= limit {
		return diffPreview{rows: rows}
	}
	firstChange := -1
	for index, row := range rows {
		if row.kind != diffContextKind {
			firstChange = index
			break
		}
	}
	if firstChange <= 0 {
		return diffPreview{
			rows:   rows[:limit],
			hidden: len(rows) - limit,
		}
	}
	end := firstChange + limit
	if end > len(rows) {
		end = len(rows)
	}
	return diffPreview{
		rows:           rows[firstChange:end],
		leadingContext: firstChange,
		hidden:         len(rows) - end,
	}
}

// diffGutterWidth 返回行号列宽，取最大行号位数且至少 3。
func diffGutterWidth(rows []diffRow) int {
	largest := 0
	for _, row := range rows {
		largest = max(largest, row.oldLine, row.newLine)
	}
	return max(3, len(strconv.Itoa(largest)))
}

// diffRowAdvance 依据一行 diff 推进下一次期望的旧、新行号。
//
// 零表示该侧行号尚未出现，调用方据此跳过跨 hunk 判断。
func diffRowAdvance(row diffRow, oldNext, newNext int) (int, int) {
	switch row.kind {
	case diffContextKind:
		return row.oldLine + 1, row.newLine + 1
	case diffRemovedKind:
		return row.oldLine + 1, newNext
	default:
		return oldNext, row.newLine + 1
	}
}

// diffRowGap 报告该行与上一行之间是否跳过了行。
func diffRowGap(row diffRow, oldNext, newNext int) bool {
	switch row.kind {
	case diffContextKind:
		if oldNext > 0 && row.oldLine != oldNext {
			return true
		}
		return newNext > 0 && row.newLine != newNext
	case diffRemovedKind:
		return oldNext > 0 && row.oldLine != oldNext
	default:
		return newNext > 0 && row.newLine != newNext
	}
}
