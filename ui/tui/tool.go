package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// toolViewArguments 是 TUI 展示工具摘要所需的通用参数子集。
type toolViewArguments struct {
	// Path 是文件或目录路径。
	Path string `json:"path"`
	// Command 是 shell 命令。
	Command string `json:"command"`
	// Pattern 是搜索或文件匹配模式。
	Pattern string `json:"pattern"`
	// Glob 是搜索文件过滤模式。
	Glob string `json:"glob"`
	// Target 是发送消息的目标 Agent。
	Target string `json:"target"`
	// ChildTurnID 是发消息目标子轮次。
	ChildTurnID string `json:"child_turn_id"`
	// Name 是技能等按名称操作的请求参数。
	Name string `json:"name"`
}

// renderToolBlock 渲染一次工具活动及其可展开输出。
func (m *model) renderToolBlock(current *block, width int) string {
	arguments := parseToolViewArguments(current.toolArguments)
	title, detail := toolActivityTitle(current.toolName, arguments)
	meta := make([]string, 0, 3)
	if duration := toolDuration(current); duration != "" {
		meta = append(meta, duration)
	}
	added, removed := totalFileChangeLines(current.toolResult)
	if added > 0 || removed > 0 {
		meta = append(meta, fmt.Sprintf("+%d -%d", added, removed))
	}

	icon := m.theme.prompt.Render("•")
	if current.toolResult != nil {
		if current.toolResult.IsError {
			icon = m.theme.error.Render("✗")
		} else {
			icon = m.theme.success.Render("✓")
		}
	}

	line := "  " + icon + " " + m.theme.tool.Render(title)
	if len(meta) > 0 {
		line += "  " + m.theme.toolMeta.Render(strings.Join(meta, " · "))
	}
	lines := []string{ansi.Truncate(line, width, "…")}

	if detail != "" {
		lines = append(lines, "    "+m.theme.faint.Render(
			ansi.Truncate(detail, max(1, width-4), "…"),
		))
	}
	if current.running {
		return strings.Join(lines, "\n")
	}
	if current.toolResult == nil {
		return strings.Join(lines, "\n")
	}

	result := *current.toolResult
	if len(result.FileChanges) > 0 {
		diffs := m.renderFileChanges(result.FileChanges, width)
		if diffs != "" {
			lines = append(lines, diffs)
		}
		return strings.Join(lines, "\n")
	}

	content := strings.TrimRight(ansi.Strip(result.Content), "\r\n")
	if content == "" {
		return strings.Join(lines, "\n")
	}
	lines = append(lines, m.renderToolOutput(content, width, result.IsError)...)
	return strings.Join(lines, "\n")
}

// renderToolOutput 渲染工具输出的紧凑预览。
func (m *model) renderToolOutput(
	content string,
	width int,
	isError bool,
) []string {
	contentLines := strings.Split(content, "\n")
	limit := len(contentLines)
	if limit > compactToolOutputLines {
		limit = compactToolOutputLines
	}

	style := m.theme.muted
	if isError {
		style = m.theme.error
	}
	lines := make([]string, 0, limit+1)
	outputWidth := max(1, width-6)
	for _, value := range contentLines[:limit] {
		wrapped := strings.Split(wrapPlain(value, outputWidth), "\n")
		for index, segment := range wrapped {
			prefix := "    " + m.theme.border.Render("│ ")
			if index > 0 {
				prefix = "      "
			}
			lines = append(lines, prefix+style.Render(segment))
		}
	}
	if limit < len(contentLines) {
		lines = append(lines, "    "+m.theme.faint.Render(
			fmt.Sprintf(
				textToolMoreLinesFormat,
				len(contentLines)-limit,
			),
		))
	}
	return lines
}

// parseToolViewArguments 解码工具参数；无法解码时返回空摘要。
func parseToolViewArguments(arguments json.RawMessage) toolViewArguments {
	var parsed toolViewArguments
	if len(arguments) == 0 {
		return parsed
	}
	_ = json.Unmarshal(arguments, &parsed)
	return parsed
}

// totalFileChangeLines 汇总一组文件改动的新增和删除行数。
func totalFileChangeLines(result *domain.ToolResult) (int, int) {
	if result == nil {
		return 0, 0
	}
	added := 0
	removed := 0
	for _, change := range result.FileChanges {
		added += change.AddedLines
		removed += change.RemovedLines
	}
	return added, removed
}

// toolDuration 返回已完成工具的紧凑耗时。
func toolDuration(current *block) string {
	if current == nil ||
		current.startedAt.IsZero() ||
		current.finishedAt.IsZero() {
		return ""
	}
	duration := current.finishedAt.Sub(current.startedAt)
	if duration < 0 {
		duration = 0
	}
	if duration < 100*time.Millisecond {
		return ""
	}
	if duration < time.Second {
		return fmt.Sprintf("%d毫秒", duration.Milliseconds())
	}
	if duration < time.Minute {
		return fmt.Sprintf("%.1f秒", duration.Seconds())
	}
	return formatElapsed(duration)
}
