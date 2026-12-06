package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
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
	// ChildTurnID 是关闭子 Agent 的目标：子轮次标识、子会话标识或 all。
	ChildTurnID string `json:"child_turn_id"`
	// Name 是技能等按名称操作的请求参数。
	Name string `json:"name"`
	// raw 是原始参数，供未知工具按字典序展示。
	raw json.RawMessage
}

// toolGroupInfo 是渲染一个工具块所需的批次上下文。
type toolGroupInfo struct {
	// size 是本次批次里的工具数量。
	size int
	// index 是当前块在批次中的位置。
	index int
	// duration 是整个批次的累计耗时。
	duration time.Duration
	// failed 是批次里失败的工具数量。
	failed int
	// running 表示批次里还有工具在运行。
	running bool
}

// single 返回只有当前工具时的批次上下文。
func toolGroupSingle() toolGroupInfo {
	return toolGroupInfo{size: 1}
}

// renderToolBlock 渲染一次工具活动：批次头 + 本次调用 + 输出。
func (m *model) renderToolBlock(
	current *block,
	width int,
	group toolGroupInfo,
) string {
	lines := make([]string, 0, 8)
	if group.size > 1 && group.index == 0 {
		lines = append(lines, m.renderToolGroupHeader(group, width))
	}
	indent := ""
	if group.size > 1 {
		indent = textToolGroupIndent
	}
	lines = append(lines, m.renderToolRow(current, width, indent))
	lines = append(lines, m.renderToolBody(current, width, indent)...)
	return strings.Join(lines, "\n")
}

// renderToolGroupHeader 渲染工具批次的状态行。
func (m *model) renderToolGroupHeader(group toolGroupInfo, width int) string {
	// 批次头用状态点而不是 ✗：✗ 留给具体的失败调用，避免一行里出现两个叉。
	glyph := textToolRunningGlyph
	glyphStyle := m.theme.success
	switch {
	case group.running:
		glyphStyle = m.runDotStyle()
	case group.failed > 0:
		glyphStyle = m.theme.error
	}
	status := textTurnDone
	statusStyle := m.theme.faint
	if group.running {
		status = textTurnRunning
		statusStyle = m.theme.running
	}

	count := textToolGroupFormat
	if group.size == 1 {
		count = textToolGroupSingleFormat
	} else {
		count = fmt.Sprintf(textToolGroupFormat, group.size)
	}
	head := glyphStyle.Render(glyph) + " " + statusStyle.Render(status) +
		m.theme.faint.Render(" · ") + m.theme.muted.Render(count)
	if group.failed > 0 && !group.running {
		head += m.theme.faint.Render(" · ") +
			m.theme.error.Render(fmt.Sprintf(textToolGroupFailureFormat, group.failed))
	}

	duration := ""
	if group.duration > 0 {
		duration = m.theme.faint.Render(formatDurationCompact(group.duration))
	}
	limit := max(1, width-textToolRowRightInset)
	return alignRight(
		strings.Repeat(" ", textToolRowLeftInset)+head,
		duration,
		min(m.metaColumn(limit), limit),
	)
}

// renderToolRow 渲染单次工具调用的活动行。
func (m *model) renderToolRow(current *block, width int, indent string) string {
	glyph, glyphStyle := m.toolStatusGlyph(current.running || current.toolResult == nil,
		current.toolResult != nil && current.toolResult.IsError)
	arguments := parseToolViewArguments(current.toolArguments)
	signature := m.toolSignature(current.toolName, arguments)

	head := indent + strings.Repeat(" ", textToolRowLeftInset) +
		glyphStyle.Render(glyph) + " " + signature
	meta := m.toolRowMeta(current)
	limit := max(1, width-textToolRowRightInset)
	target := min(m.metaColumn(limit), limit)
	if used := ansi.StringWidth(head) + ansi.StringWidth(meta) + 2; used > target {
		target = min(limit, used)
	}
	return alignRight(head, meta, target)
}

// toolSignature 渲染调用签名：工具名最亮、参数值次之、语法符号最暗。
func (m *model) toolSignature(name string, arguments toolViewArguments) string {
	label := name
	if strings.TrimSpace(label) == "" {
		label = "tool"
	}
	head := m.theme.tool.Render(label)
	pairs := toolArgumentPairs(name, arguments)
	if len(pairs) == 0 {
		return head
	}
	rendered := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		rendered = append(rendered, m.theme.faint.Render(pair.key+"=")+
			m.theme.muted.Render(pair.value))
	}
	return head + m.theme.faint.Render("(") +
		strings.Join(rendered, m.theme.faint.Render(" · ")) +
		m.theme.faint.Render(")")
}

// renderToolBody 渲染工具结果正文。
//
// 正文从调用行签名首字符右侧一格起排，右边界再收一格：结果因此比调用行
// 明显内缩，看起来是挂在调用下面的一块内容，而不是接着调用行继续往下写。
func (m *model) renderToolBody(current *block, width int, indent string) []string {
	if current.toolResult == nil {
		return nil
	}
	result := *current.toolResult
	bodyIndent := indent + strings.Repeat(" ", toolBodyInset(width))
	bodyWidth := max(1, width-textToolBodyRightInset)
	if len(result.FileChanges) > 0 {
		return m.renderFileChanges(result.FileChanges, bodyWidth, bodyIndent)
	}
	content := strings.TrimRight(ansi.Strip(result.Content), "\r\n")
	if content == "" {
		return nil
	}
	return m.renderToolOutput(content, bodyWidth, bodyIndent, result.IsError)
}

// toolBodyInset 返回结果正文左侧的留白列数。
//
// 窄终端退回两格：44 列里多让的几格会挤掉 diff 和日志的内容宽度，把单词
// 拆成两行，那时内容比缩进重要。
func toolBodyInset(width int) int {
	if width < textToolBodyInsetMinWidth {
		return textToolNarrowBodyInset
	}
	return textToolBodyInset
}

// renderToolOutput 渲染工具输出的首尾预览。
//
// 每条源行按可用宽度截断而不是硬换行：换行会让一行表格或日志膨胀成三四行
// 屏显，八行预览就变成一整屏，既难扫读也数不清。完整内容仍在工具结果里，
// 需要细节时由 Agent 重新读取。
func (m *model) renderToolOutput(
	content string,
	width int,
	indent string,
	isError bool,
) []string {
	style := m.theme.muted
	limit := compactToolOutputLines
	if isError {
		style = m.theme.text
		limit = errorToolOutputLines
	}
	all := toolOutputLines(content)
	available := max(1, width-ansi.StringWidth(indent))
	lines := make([]string, 0, limit+1)
	emit := func(raw []string) {
		for _, value := range raw {
			text := ansi.Truncate(value, available, "…")
			lines = append(lines, indent+style.Render(text))
		}
	}

	if len(all) <= limit {
		emit(all)
		return lines
	}
	head := limit / 2
	tail := limit - head
	emit(all[:head])
	lines = append(lines, indent+m.theme.faint.Render(fmt.Sprintf(
		textMoreLinesFormat, len(all)-limit,
	)))
	emit(all[len(all)-tail:])
	return lines
}

// toolOutputLines 把工具输出切成展示行：展开制表符、去掉行尾空白，
// 并把连续空行折叠成一行，避免预览被空白占满。
func toolOutputLines(content string) []string {
	raw := strings.Split(content, "\n")
	lines := make([]string, 0, len(raw))
	for _, value := range raw {
		text := strings.ReplaceAll(value, "\t", "    ")
		text = strings.ReplaceAll(text, "\r", "")
		text = strings.TrimRight(text, " ")
		if text == "" && len(lines) > 0 && lines[len(lines)-1] == "" {
			continue
		}
		lines = append(lines, text)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// toolStatusGlyph 返回工具状态字形及其样式。
func (m *model) toolStatusGlyph(running bool, failed bool) (string, lipgloss.Style) {
	switch {
	case running:
		return textToolRunningGlyph, m.runDotStyle()
	case failed:
		return textToolErrorGlyph, m.theme.error
	default:
		return textToolDoneGlyph, m.theme.success
	}
}

// toolRowMeta 返回工具行右侧的改动统计与耗时。
func (m *model) toolRowMeta(current *block) string {
	parts := make([]string, 0, 2)
	added, removed := totalFileChangeLines(current.toolResult)
	if added > 0 || removed > 0 {
		parts = append(parts, m.theme.statAdd.Render(fmt.Sprintf("+%d", added))+" "+
			m.theme.statRemove.Render(fmt.Sprintf("−%d", removed)))
	}
	if duration := toolDuration(current); duration != "" {
		parts = append(parts, m.theme.faint.Render(duration))
	}
	return strings.Join(parts, m.theme.faint.Render(" · "))
}

// toolGroupDuration 汇总一组工具块的累计耗时。
func toolGroupDuration(blocks []*block) time.Duration {
	total := time.Duration(0)
	for _, current := range blocks {
		if current == nil || current.startedAt.IsZero() || current.finishedAt.IsZero() {
			continue
		}
		total += current.finishedAt.Sub(current.startedAt)
	}
	return total
}

// toolGroupFailed 统计一组工具块里的失败数量。
func toolGroupFailed(blocks []*block) int {
	failed := 0
	for _, current := range blocks {
		if current == nil || current.toolResult == nil {
			continue
		}
		if current.toolResult.IsError {
			failed++
		}
	}
	return failed
}

// toolGroupRunning 报告一组工具块里是否还有运行中的工具。
func toolGroupRunning(blocks []*block) bool {
	for _, current := range blocks {
		if current == nil {
			continue
		}
		if current.running || current.toolResult == nil {
			return true
		}
	}
	return false
}

// parseToolViewArguments 解码工具参数；无法解码时返回空摘要。
func parseToolViewArguments(arguments json.RawMessage) toolViewArguments {
	var parsed toolViewArguments
	if len(arguments) == 0 {
		return parsed
	}
	_ = json.Unmarshal(arguments, &parsed)
	parsed.raw = arguments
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
	if duration < 100*time.Millisecond {
		return ""
	}
	return formatDurationCompact(duration)
}

// formatDurationCompact 把耗时格式化为 1.2s / 1m03s 形式。
func formatDurationCompact(duration time.Duration) string {
	if duration < 0 {
		duration = 0
	}
	switch {
	case duration < time.Minute:
		return fmt.Sprintf("%.1fs", duration.Seconds())
	case duration < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(duration.Minutes()), int(duration.Seconds())%60)
	default:
		return fmt.Sprintf("%dh%02dm", int(duration.Hours()), int(duration.Minutes())%60)
	}
}

// metaColumn 返回右对齐元信息的目标列。
//
// 宽终端下封顶，避免耗时被推到屏幕最右侧，扫读时眼睛不需要横跳。
func (m *model) metaColumn(width int) int {
	return min(width, textMetaColumn)
}

// alignRight 把右侧元信息推到同一列，左侧过长时先截断。
func alignRight(left string, right string, width int) string {
	if right == "" {
		return ansi.Truncate(left, width, "…")
	}
	rightWidth := ansi.StringWidth(right)
	available := max(8, width-rightWidth-2)
	left = ansi.Truncate(left, available, "…")
	gap := max(2, width-ansi.StringWidth(left)-rightWidth)
	return left + strings.Repeat(" ", gap) + right
}
