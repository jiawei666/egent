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
) string {
	parts := make([]string, 0, len(changes))
	for _, change := range changes {
		if len(changes) > 1 {
			added := m.theme.success.Render(fmt.Sprintf("+%d", change.AddedLines))
			removed := m.theme.error.Render(fmt.Sprintf("-%d", change.RemovedLines))
			path := m.theme.tool.Render(ansi.Truncate(
				ansi.Strip(change.Path),
				max(1, width-16),
				"…",
			))
			parts = append(parts, "    "+path+"  "+added+" "+removed)
		}
		if rendered := m.renderFileChange(change, width); rendered != "" {
			parts = append(parts, rendered)
		}
	}
	return strings.Join(parts, "\n")
}

// renderFileChange 渲染单个文件改动的紧凑预览。
func (m *model) renderFileChange(
	change domain.FileChange,
	width int,
) string {
	rows := parseUnifiedDiff(change.UnifiedDiff)
	if len(rows) == 0 {
		return ""
	}
	visible := selectDiffPreview(rows, diffPreviewLines)
	lines := make([]string, 0, len(visible.rows)+2)
	if visible.leadingContext > 0 {
		lines = append(lines, m.theme.faint.Render(
			fmt.Sprintf(
				"      "+textDiffContextLinesFormat,
				visible.leadingContext,
			),
		))
	}
	for _, row := range visible.rows {
		lines = append(lines, m.renderDiffRow(row, width))
	}
	if visible.hidden > 0 {
		lines = append(lines, m.theme.faint.Render(
			fmt.Sprintf(
				"      "+textDiffMoreLinesFormat,
				visible.hidden,
			),
		))
	}
	return strings.Join(lines, "\n")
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
// 接近黑色的上下文行而看不到红绿变更行。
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

// renderDiffRow 渲染一行带整行底色的 diff。
func (m *model) renderDiffRow(row diffRow, width int) string {
	numberWidth := 4
	oldNumber := strings.Repeat(" ", numberWidth)
	newNumber := strings.Repeat(" ", numberWidth)
	if row.oldLine > 0 {
		oldNumber = fmt.Sprintf("%*d", numberWidth, row.oldLine)
	}
	if row.newLine > 0 {
		newNumber = fmt.Sprintf("%*d", numberWidth, row.newLine)
	}
	marker := string(row.kind)
	rowStyle := m.theme.diffContext
	markerStyle := m.theme.faint
	switch row.kind {
	case diffAddedKind:
		rowStyle = m.theme.diffAdd
		markerStyle = m.theme.success
	case diffRemovedKind:
		rowStyle = m.theme.diffRemove
		markerStyle = m.theme.error
	}
	numberStyle := m.theme.diffLineNumber
	markerStyle = markerStyle.Bold(true)
	if row.kind != diffContextKind {
		background := rowStyle.GetBackground()
		numberStyle = numberStyle.Background(background)
		markerStyle = markerStyle.Background(background)
	}

	numberPrefix := "    " + oldNumber + " " + newNumber + " "
	prefixWidth := ansi.StringWidth(numberPrefix) + 2
	available := max(1, width-prefixWidth)
	text := wrapPlain(ansi.Strip(row.text), available)
	wrapped := strings.Split(text, "\n")
	lines := make([]string, 0, len(wrapped))
	for index, segment := range wrapped {
		padding := strings.Repeat(
			" ",
			max(0, width-prefixWidth-ansi.StringWidth(segment)),
		)
		if index == 0 {
			lines = append(
				lines,
				numberStyle.Render(numberPrefix)+
					markerStyle.Render(marker+" ")+
					rowStyle.Render(segment+padding),
			)
			continue
		}
		lines = append(
			lines,
			rowStyle.Render(strings.Repeat(" ", prefixWidth)+segment+padding),
		)
	}
	return strings.Join(lines, "\n")
}
