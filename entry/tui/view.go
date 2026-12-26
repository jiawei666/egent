package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	runewidth "github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

const (
	// transcriptGutter 是 transcript 内容距离终端左侧的空格数。
	transcriptGutter = 2
	// composerIndent 是宽终端下输入卡片的左右缩进。
	composerIndent = 1
	// contextBarCells 是上下文进度条的最小格数。
	contextBarCells = 10
	// contextBarCellsMax 是宽终端下进度条的格数上限。
	//
	// 每格只能上一个颜色，格子太少相邻格色差明显；但整条也不能太占宽度，
	// 所以宽终端只比窄屏多两格。
	contextBarCellsMax = 12
	// contextBarFilled 是进度条已占用格子的字符。
	contextBarFilled = "█"
	// contextBarEmpty 是进度条未占用格子的字符。
	contextBarEmpty = "░"
	// contextBarLightTint 是渐变起点向白色混合的比例，让左端更浅。
	//
	// 跨度收窄一些：整条只有十格，跨度过大会让相邻两格看起来是两块色条
	// 而不是一段渐变。
	contextBarLightTint = 0.38
	// contextBarDarkTint 是渐变终点向黑色混合的比例，让右端更深。
	contextBarDarkTint = 0.20
	// userArrow 是历史用户输入左侧的提示箭头。
	userArrow = "❯"
	// userIndent 是用户输入块相对终端左侧的缩进。
	userIndent = "  "
)

// View 渲染完整的终端界面。
func (m *model) View() string {
	if !m.ready {
		return m.theme.muted.Render(textStarting)
	}
	return m.applySelection(m.frameView())
}

// frameView 渲染整屏：上方是可滚动的历史，下方是贴住屏幕底部的固定栏。
//
// 整帧行数只在这里决定：先渲染固定栏，视口拿走剩下的行数，两份相加必然等于
// 终端高度，所以不再需要「超了就裁、少了就补」的收尾。固定栏每帧重新渲染
// 一次即可（它只有几行），状态行和输入卡片因此总是当前状态。
//
// 历史不足一屏时多出来的空行留在视口内部，固定栏仍然贴着屏幕底部。空行不能
// 补在固定栏下方：那样整帧以换行结尾，终端会随之上滚一行，渲染器下一帧按自己
// 的行号挪光标就和屏幕错位，残影正是这么留下来的。
func (m *model) frameView() string {
	chrome, rows := m.chromeLayout()
	m.chrome = chrome
	m.viewport.Width = m.width
	m.viewport.Height = rows
	if rows <= 0 {
		return sanitizeFrameLines([]string{chrome}, m.width)[0]
	}
	lines := strings.Split(m.viewport.View(), "\n")
	if len(lines) > rows {
		lines = lines[:rows]
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	lines = append(lines, strings.Split(chrome, "\n")...)
	return strings.Join(sanitizeFrameLines(lines, m.width), "\n")
}

// frameTabWidth 是制表符展开后的对齐宽度，与终端默认制表位一致。
const frameTabWidth = 8

// sanitizeFrameLines 清掉每行里的控制字符，并把行裁到终端宽度以内。
//
// 终端会解释行内的控制字符：换页 \f 与垂直制表 \v 等同于换行，\r 把光标拉
// 回行首，制表符把光标推到下一个制表位。任何一处都会让一行占掉两行，整帧因此
// 比屏幕高、终端上滚一行，渲染器下一帧按行号写就把下半屏（固定栏）写到错位的
// 行上；渲染器又认为这几行没变，于是再也不重画它们——界面上就是历史文本跑进
// 固定栏、输入框边框缺一半、固定块整段消失，直到重新启动。
//
// 工具结果天然带这些字符（pdftotext 在页与页之间输出 \f），所以整帧出口必须
// 统一兜一次，不能指望每个上游都干净。
func sanitizeFrameLines(lines []string, width int) []string {
	for index, line := range lines {
		if line == "" {
			continue
		}
		cleaned := sanitizeFrameLine(line)
		if width > 0 && ansi.StringWidth(cleaned) > width {
			clamped := ansi.Truncate(cleaned, width, "")
			if strings.Contains(cleaned, "\x1b[") {
				// 截断可能把行尾的样式重置一起切掉，补一个，免得颜色渗到下一行。
				clamped += "\x1b[0m"
			}
			cleaned = clamped
		}
		lines[index] = cleaned
	}
	return lines
}

// sanitizeFrameLine 返回一行里可以安全写进终端的内容。
//
// 样式序列原样保留，制表符按终端制表位换成空格，其余控制字符直接丢掉：它们
// 都不占显示列，留着只会让终端挪光标。
func sanitizeFrameLine(line string) string {
	if !strings.ContainsFunc(line, func(r rune) bool {
		return r < 0x20 && r != 0x1b || r == 0x7f
	}) {
		return line
	}
	var output strings.Builder
	output.Grow(len(line))
	column := 0
	for index := 0; index < len(line); {
		if line[index] == 0x1b {
			end := escapeSequenceEnd(line, index)
			output.WriteString(line[index:end])
			index = end
			continue
		}
		current, size := utf8.DecodeRuneInString(line[index:])
		index += size
		switch {
		case current == '\t':
			spaces := frameTabWidth - column%frameTabWidth
			output.WriteString(strings.Repeat(" ", spaces))
			column += spaces
		case current < 0x20 || current == 0x7f:
			continue
		default:
			output.WriteRune(current)
			column += runewidth.RuneWidth(current)
		}
	}
	return output.String()
}

// escapeSequenceEnd 返回从 start 开始的转义序列结束位置（不含）。
//
// 只把 CSI 序列交给终端，其余转义（OSC 等）一并丢掉：画面文本里不需要它们，
// 而它们的终止符各不相同，留着容易把后面的内容当成参数。
func escapeSequenceEnd(line string, start int) int {
	end := start + 1
	if end < len(line) && line[end] == '[' {
		end++
		for end < len(line) && (line[end] < 0x40 || line[end] > 0x7e) {
			end++
		}
		if end < len(line) {
			end++
		}
		return end
	}
	return min(end, len(line))
}

// chromeLayout 返回固定栏内容和它上面留给历史的行数。
//
// 帮助面板、会话切换器和斜杠菜单都可能比终端还高（小窗口里尤其明显）。此时
// 从上方裁掉：输入卡片贴着底部，是唯一必须留下的内容；面板本身有滚动和筛选，
// 裁掉顶部比把输入框挤出屏幕更有用。至少给历史留一行；终端只剩一两行时历史
// 让位，只画固定栏最底部。
func (m *model) chromeLayout() (string, int) {
	lines := strings.Split(m.chromeView(), "\n")
	if m.height <= 0 {
		return strings.Join(lines, "\n"), 0
	}
	if m.height == 1 {
		// 只剩一行时历史完全让位：输入卡片最底部那一行是唯一还有用的内容。
		return lines[len(lines)-1], 0
	}
	if keep := m.height - 1; len(lines) > keep {
		lines = lines[len(lines)-keep:]
	}
	return strings.Join(lines, "\n"), max(0, m.height-len(lines))
}

// transcriptView 渲染当前 transcript 的全部块。
func (m *model) transcriptView() string {
	width := m.contentWidth()
	lines := make([]string, 0, len(m.blocks)+2)
	lines = append(lines, m.welcomeView(m.width), "")
	var previous blockKind
	for index := 0; index < len(m.blocks); {
		current := m.blocks[index]
		if index > 0 && needsBlockGap(previous, current.kind) {
			lines = append(lines, "")
		}
		previous = current.kind
		if current.kind != blockTool {
			lines = append(lines, m.renderBlock(current, width))
			index++
			continue
		}

		// 连续的工具块组成一个批次，批次头只在第一块上渲染。
		end := index
		for end < len(m.blocks) && m.blocks[end].kind == blockTool {
			end++
		}
		group := m.blocks[index:end]
		info := toolGroupInfo{
			size:     len(group),
			duration: toolGroupDuration(group),
			failed:   toolGroupFailed(group),
			running:  toolGroupRunning(group),
		}
		for offset, member := range group {
			info.index = offset
			if offset > 0 {
				// 同一批次里相邻的工具块之间留一行空白：缩进只说明它们属于同一批，
				// 结果正文紧接下一个调用行时仍读成一条流水账，看不出一次调用在哪里结束。
				lines = append(lines, "")
			}
			// 工具块自带左右留白（调用行 1 格、结果另算），按终端宽度而不是
			// 内容区宽度渲染，否则每侧会多让出 contentWidth 预留的两列。
			lines = append(lines, m.renderBlockGroup(member, m.width, info))
		}
		index = end
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// scrollContentView 返回滚动视口里的内容，只有 transcript。
//
// 状态行和输入卡片已经移到固定栏（chromeView），这里不拼接它们：滚动区
// 只跟随历史，内容不变时整段字符串不用重建。
func (m *model) scrollContentView() string {
	return m.transcriptView()
}

// chromeView 渲染视口下方固定不滚动的部分。
//
// 顺序自下而上与原来一致：待插入输入、运行状态行、输入卡片，最后是帮助
// 面板；开头留一行空白，保持和 transcript 之间的间隔。
func (m *model) chromeView() string {
	parts := []string{""}
	if header := m.headerView(); header != "" {
		// 目标和清单是常驻状态，合成一块放在最上面：运行状态行只说明"在跑"，
		// 目标说明"为了什么"，清单说明"这一轮在做什么、做到哪了"。
		parts = append(parts, header, "")
	}
	if pending := m.pendingSteerView(); pending != "" {
		// 待插入输入和运行状态行之间留一行空白，避免两段元信息粘在一起。
		parts = append(parts, pending, "")
	}
	hasStatus := false
	if status := m.statusLineView(); status != "" {
		parts = append(parts, status)
		hasStatus = true
	}
	if hasStatus {
		// 运行状态行和下方 dock（切换面板、输入卡片）之间留一行间隔。
		parts = append(parts, "")
	}
	parts = append(parts, m.composerDock())
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

// headerView 渲染固定栏最上面那块：目标与清单合在一起。
//
// 目标是这一块内容的标题，清单是它下面的条目；两块本来就在回答同一个问题
// （为了什么、做到哪了），分开画只会多出一行标签和一行空行。
func (m *model) headerView() string {
	if m.helpVisible {
		return ""
	}
	leftInset, rightInset := composerContentInsets(m.width)
	width := max(1, m.width-leftInset-rightInset)
	lines := make([]string, 0, maxPlanLines+4)
	if m.goal != nil {
		lines = append(lines, m.goalLines(width)...)
	}
	lines = append(lines, m.planLines(width)...)
	if len(lines) == 0 {
		return ""
	}
	prefix := strings.Repeat(" ", leftInset)
	for index := range lines {
		lines[index] = prefix + lines[index]
	}
	return strings.Join(lines, "\n")
}

// maxPlanLines 是固定栏最多展示的清单行数，超出部分滚动查看。
//
// 清单是"本轮做什么"，不是项目档案：窗口固定 5 行，长清单让位给上下指示行。
const maxPlanLines = 5

// goalBarView 渲染输入框上方的目标条：完成标准和结束状态。
//
// 目标条只回答"要达成什么、还在不在推进"：计划与进度在下面的清单块里，
// 两块各自独立，谁也撑不大谁。
func (m *model) goalBarView() string {
	if m.goal == nil || m.helpVisible {
		return ""
	}
	leftInset, rightInset := composerContentInsets(m.width)
	width := max(1, m.width-leftInset-rightInset)
	lines := m.goalLines(width)
	if len(lines) == 0 {
		return ""
	}
	prefix := strings.Repeat(" ", leftInset)
	for index := range lines {
		lines[index] = prefix + lines[index]
	}
	return strings.Join(lines, "\n")
}

// goalPanelHeight 返回目标条在固定栏里占的行数。
func (m *model) goalPanelHeight() int {
	view := m.goalBarView()
	if view == "" {
		return 0
	}
	return strings.Count(view, "\n") + 1
}

// goalLines 构造目标条的显示行：主行、阻塞原因、轮次。
func (m *model) goalLines(width int) []string {
	goal := m.goal
	lines := []string{m.goalHeaderLine(width)}
	if goal.GetBlockedReason() != "" {
		// 原因行不挂警示图标：状态已经在主行的标签里，再加一个符号只是噪音。
		reason := ansi.Truncate(goal.GetBlockedReason(), max(8, width-4), "…")
		lines = append(lines, "  "+m.theme.muted.Render(reason))
	}
	return lines
}

// goalHeaderLine 渲染目标主行：完成标准和结束状态说明。
//
// 主行不画状态图标：状态由行尾标签的颜色表达，少一个符号就少一处抢视线
// 的地方。
func (m *model) goalHeaderLine(width int) string {
	goal := m.goal
	label := goalStatusLabel(goal.GetStatus())
	labelText := ""
	labelWidth := 0
	if label != "" {
		labelStyle := m.theme.faint
		if goal.GetStatus() == egentv2.GoalStatus_GOAL_STATUS_PAUSED || goal.GetStatus() == egentv2.GoalStatus_GOAL_STATUS_BLOCKED {
			labelStyle = m.theme.warning
		}
		labelText = " " + labelStyle.Render("· "+label)
		labelWidth = ansi.StringWidth(label) + 2
	}
	// 标题前挂一个 goal 标识：固定栏里还有清单、运行状态行和输入卡片，
	// 一眼能看出这一块是目标而不是别的提示。
	badge := m.theme.faint.Render(textGoalPanelTitle + " · ")
	badgeWidth := ansi.StringWidth(textGoalPanelTitle) + 3
	// 轮次跟着主行，用括号收在判据后面：它是这个目标的进度注脚，单独占一行
	// 会把目标条撑成两行，而固定栏里每多一行都要从 transcript 里扣。
	turnsText := ""
	turnsWidth := 0
	if turns := goalTurnsText(goal); turns != "" {
		turnsText = " " + m.theme.faint.Render("("+turns+")")
		turnsWidth = ansi.StringWidth(turns) + 3
	}
	objectiveWidth := max(8, width-labelWidth-badgeWidth-turnsWidth)
	objective := ansi.Truncate(goal.GetObjective(), objectiveWidth, "…")
	objectiveStyle := m.theme.text.Bold(true)
	if goal.GetStatus() == egentv2.GoalStatus_GOAL_STATUS_COMPLETED {
		objectiveStyle = m.theme.faint
	}
	return badge + objectiveStyle.Render(objective) + turnsText + labelText
}

// goalTurnsText 返回主行展示的轮次文案；还停在第一轮时不展示。
func goalTurnsText(goal *egentv2.Goal) string {
	if goal == nil || goal.GetTurnsStarted() <= 1 {
		return ""
	}
	return fmt.Sprintf("%d/%d turns", goal.GetTurnsStarted(), goal.GetMaxTurns())
}

// planView 渲染输入框上方的清单块：本轮要做的事和进行到哪一条。
//
// 清单不依赖目标：没有目标也能有清单（普通多步任务同样适用），所以它自己
// 判断显隐，只在真的有内容时出现。
func (m *model) planView() string {
	if len(m.todos) == 0 || m.helpVisible {
		return ""
	}
	leftInset, rightInset := composerContentInsets(m.width)
	width := max(1, m.width-leftInset-rightInset)
	lines := m.planLines(width)
	if len(lines) == 0 {
		return ""
	}
	prefix := strings.Repeat(" ", leftInset)
	for index := range lines {
		lines[index] = prefix + lines[index]
	}
	return strings.Join(lines, "\n")
}

// planPanelHeight 返回清单块在固定栏里占的行数。
func (m *model) planPanelHeight() int {
	view := m.planView()
	if view == "" {
		return 0
	}
	return strings.Count(view, "\n") + 1
}

// planLines 构造清单的显示行：窗口内的条目。
//
// 不画"还有几条"的指示行：窗口默认贴住进行中的那条，条目一多就整窗跟着
// 往下走，多出来的一行留给条目本身更值。
func (m *model) planLines(width int) []string {
	if len(m.todos) == 0 {
		return nil
	}
	lines := make([]string, 0, maxPlanLines+1)
	if m.goal == nil {
		lines = append(lines, m.theme.faint.Render(textPlanPanelTitle))
	}
	start := m.planWindow()
	end := min(len(m.todos), start+maxPlanLines)
	for _, item := range m.todos[start:end] {
		lines = append(lines, m.renderPlanItem(item, width))
	}
	return lines
}

// planWindow 返回清单窗口的起始下标。
//
// 默认把进行中的那条放在窗口第一行：模型每完成一条，窗口就跟着往下走一条，
// 一路跟到清单末尾。用户滚过之后切成手动模式，直到换轮或清单清空。
func (m *model) planWindow() int {
	total := len(m.todos)
	if total <= maxPlanLines {
		return 0
	}
	maxStart := total - maxPlanLines
	if m.planManual {
		return clamp(m.planOffset, 0, maxStart)
	}
	// 进行中的那条贴近末尾时贴住末尾，窗口里不留空行。
	return min(planFocusIndex(m.todos), maxStart)
}

// planFocusIndex 返回窗口应当对焦的条目：优先进行中，其次第一个待办。
func planFocusIndex(items []*egentv2.TodoItem) int {
	pending := -1
	for index, item := range items {
		if item.GetStatus() == egentv2.TodoStatus_TODO_STATUS_DONE {
			continue
		}
		if item.GetStatus() == egentv2.TodoStatus_TODO_STATUS_IN_PROGRESS {
			return index
		}
		if pending < 0 {
			pending = index
		}
	}
	if pending < 0 {
		return max(0, len(items)-1)
	}
	return pending
}

// resetPlanWindow 让清单窗口回到自动跟随。
func (m *model) resetPlanWindow() {
	m.planOffset = 0
	m.planManual = false
}

// planScroll 按方向滚动清单窗口，返回是否真的滚动了。
func (m *model) planScroll(delta int) bool {
	total := len(m.todos)
	if total <= maxPlanLines {
		return false
	}
	start := m.planWindow()
	next := clamp(start+delta, 0, total-maxPlanLines)
	if next == start && m.planManual {
		return false
	}
	m.planManual = true
	m.planOffset = next
	return true
}

// renderPlanItem 渲染一条清单行。
//
// 状态用方括号里的一个字符表示：`[ ]` 待办、`[~]` 进行中、`[x]` 已完成。
// 清单不转圈：它说明的是这一轮要做的事，不是"正在跑"，动画留给状态行。
func (m *model) renderPlanItem(item *egentv2.TodoItem, width int) string {
	marker := "[ ]"
	markerStyle := m.theme.faint
	textStyle := m.theme.muted
	switch item.GetStatus() {
	case egentv2.TodoStatus_TODO_STATUS_DONE:
		marker = "[x]"
		textStyle = m.theme.faint.Strikethrough(true)
	case egentv2.TodoStatus_TODO_STATUS_IN_PROGRESS:
		marker = "[~]"
		markerStyle = m.theme.running
		textStyle = m.theme.text
	}
	indent := "  "
	available := max(8, width-ansi.StringWidth(indent)-ansi.StringWidth(marker)-1)
	text := ansi.Truncate(item.GetText(), available, "…")
	return indent + markerStyle.Render(marker) + " " + textStyle.Render(text)
}

// goalStatusLabel 返回目标条上的状态说明；进行中的目标不额外标注。
func goalStatusLabel(status egentv2.GoalStatus) string {
	switch status {
	case egentv2.GoalStatus_GOAL_STATUS_COMPLETED:
		return textGoalBarCompleted
	case egentv2.GoalStatus_GOAL_STATUS_BLOCKED:
		return textGoalBarBlocked
	case egentv2.GoalStatus_GOAL_STATUS_PAUSED:
		return textGoalBarPaused
	default:
		return ""
	}
}

// statusLineView 渲染输入框上方的运行状态行。
//
// 运行中或启动中时状态文字带一道循环扫过的亮带；排队提示保持静态。
func (m *model) statusLineView() string {
	if m.helpVisible {
		return ""
	}
	if !(m.starting || m.running || m.queuedCount > 0 || m.completedElapsed > 0) {
		return ""
	}
	leftInset, rightInset := composerContentInsets(m.width)
	width := max(1, m.width-leftInset-rightInset)
	text := m.statusText(width)
	if text == "" {
		return ""
	}
	return strings.Repeat(" ", leftInset) + text
}

// pendingSteerView 渲染运行状态行上方尚未确认插入的输入。
//
// 插话要等 Runtime 真正把它写进消息日志后才换成普通用户块，期间先用一条
// 主色竖线加暗色正文停在状态行上方：比正文轻，比状态行重，不铺底色也不加
// 文字标签，避免和刚提交的用户块混在一起。
func (m *model) pendingSteerView() string {
	if len(m.pendingSteers) == 0 {
		return ""
	}
	leftInset, rightInset := composerContentInsets(m.width)
	width := max(8, m.width-leftInset-rightInset)
	limit := min(len(m.pendingSteers), maxPendingSteerLines)
	lines := make([]string, 0, limit+1)
	for index := 0; index < limit; index++ {
		lines = append(lines, m.pendingSteerLine(m.pendingSteers[index], width))
	}
	if rest := len(m.pendingSteers) - limit; rest > 0 {
		lines = append(lines, m.theme.pendingText.Render(fmt.Sprintf(
			textPendingSteerMoreFormat, rest,
		)))
	}
	padding := strings.Repeat(" ", leftInset)
	return padding + strings.Join(lines, "\n"+padding)
}

// pendingSteerLine 渲染一条待插入输入。
func (m *model) pendingSteerLine(pending pendingSteer, width int) string {
	label := m.theme.pendingLabel
	text := m.theme.pendingText
	suffix := ""
	if pending.failed {
		label = m.theme.pendingFailedLabel
		text = m.theme.pendingFailedText
		suffix = "  " + textPendingSteerFailed
	}
	prefix := "[" + textPendingSteerLabel + "] "
	available := max(
		4,
		width-ansi.StringWidth(prefix)-ansi.StringWidth(suffix),
	)
	body := ansi.Truncate(oneLine(pending.display), available, "…")
	return label.Render(prefix) + text.Render(body+suffix)
}

// welcomeView 渲染 transcript 顶部常驻的品牌和操作提示。
func (m *model) welcomeView(width int) string {
	// 和输入卡片共用一套几何：同样的缩进、同样的宽度。快捷键方框铺满卡片
	// 那么宽，左右边框和输入框对齐；字标和副标题仍是居中排版。
	indent, cardWidth, _ := composerLayout(width)
	indentSpaces := strings.Repeat(" ", indent)
	logo := prefixLines(m.welcomeLogo(cardWidth), indentSpaces)
	subtitle := prefixLines(centerWelcomeLines(
		m.theme.muted.Render(truncateWelcomeText(
			textWelcomeSubtitle,
			cardWidth,
		)),
		cardWidth,
	), indentSpaces)
	hint := prefixLines(m.welcomeShortcutBox(cardWidth), indentSpaces)
	return strings.Join([]string{
		"",
		logo,
		subtitle,
		"",
		hint,
	}, "\n")
}

// needsBlockGap 报告两类相邻 transcript 块之间是否需要空行。
func needsBlockGap(previous blockKind, current blockKind) bool {
	previousActivity := previous == blockTool
	currentActivity := current == blockTool
	return !(previousActivity && currentActivity)
}

// renderBlock 渲染单个 transcript 块并复用未变化的缓存。
func (m *model) renderBlock(current *block, width int) string {
	return m.renderBlockGroup(current, width, toolGroupSingle())
}

// renderBlockGroup 按批次上下文渲染一个 transcript 块并复用缓存。
func (m *model) renderBlockGroup(
	current *block,
	width int,
	group toolGroupInfo,
) string {
	if current.cached != "" &&
		current.cachedRevision == current.revision &&
		current.cachedWidth == width &&
		current.cachedGroupSize == group.size &&
		current.cachedGroupIndex == group.index {
		return current.cached
	}

	var rendered string
	switch current.kind {
	case blockUser:
		// 用户输入底色块铺满终端宽度，左侧不留额外空白。
		rendered = m.renderUserBlock(current, m.width)
	case blockAssistant:
		rendered = m.renderAssistantBlock(current, width)
	case blockTool:
		rendered = m.renderToolBlock(current, width, group)
	case blockNotice:
		rendered = m.renderNoticeBlock(current, width)
	case blockError:
		rendered = m.renderErrorBlock(current, width)
	}

	current.cached = rendered
	current.cachedRevision = current.revision
	current.cachedWidth = width
	current.cachedGroupSize = group.size
	current.cachedGroupIndex = group.index
	return rendered
}

// renderUserBlock 用反色底色块渲染直接用户输入，与上下文消息区分。
//
// 底色由终端自身的前景和背景互换得到，不写死颜色；每行补齐到整块宽度，
// 让历史输入看起来是一段连续高亮区域。
func (m *model) renderUserBlock(current *block, width int) string {
	width = max(1, width)
	text := wrapPlain(ansi.Strip(current.text), max(1, width-2))
	lines := strings.Split(text, "\n")
	if current.meta != "" {
		lines[0] += " " + current.meta
	}
	rendered := make([]string, 0, len(lines)+2)
	// 上下内边距与文字共用同一块底色，看起来是一整块带留白的输入区域。
	blank := m.theme.userBlock.Render(strings.Repeat(" ", width))
	rendered = append(rendered, blank)
	for _, line := range lines {
		line = ansi.Truncate("  "+line, width, "…")
		padding := strings.Repeat(" ", max(0, width-ansi.StringWidth(line)))
		rendered = append(rendered, m.theme.userBlock.Render(line+padding))
	}
	rendered = append(rendered, blank)
	return strings.Join(rendered, "\n")
}

// renderAssistantBlock 按当前内容渲染 Markdown，并在流式阶段追加光标。
func (m *model) renderAssistantBlock(current *block, width int) string {
	plain := ansi.Strip(current.text)
	rendered := m.renderAssistantMarkdown(current, plain)
	if rendered == "" {
		rendered = plain
	}
	result := indentLines(rendered, "  ")
	if current.streaming && current.text != "" {
		result = appendCursor(result, m.theme.prompt.Render("▍"))
	}
	return result
}

// renderAssistantMarkdown 渲染助手正文：流式期间只重排还没定稿的尾巴。
//
// 空行结束一个段落，它之前的内容不会再被后续增量改写，所以渲染一次就缓存
// 得住；否则每来一批增量都要把越来越长的全文重新排版一遍，长回复会一路卡
// 到收尾。定稿后整块重排一次，最终画面上不留前缀拼接的痕迹。
func (m *model) renderAssistantMarkdown(current *block, plain string) string {
	if !current.streaming {
		return m.markdown.render(plain)
	}
	prefix, tail := splitStreamingMarkdown(plain)
	if prefix != current.markdownPrefix {
		// 前缀只会向后延长：只渲染新定稿的那一段，接在已有结果后面。
		stable := prefix
		if strings.HasPrefix(prefix, current.markdownPrefix) {
			stable = prefix[len(current.markdownPrefix):]
		} else {
			current.markdownPrefixRendered = ""
		}
		current.markdownPrefix = prefix
		if rendered := m.markdown.render(strings.TrimSpace(stable)); rendered != "" {
			if current.markdownPrefixRendered == "" {
				current.markdownPrefixRendered = rendered
			} else {
				current.markdownPrefixRendered += "\n\n" + rendered
			}
		}
	}
	renderedTail := m.markdown.render(tail)
	switch {
	case current.markdownPrefix == "":
		return renderedTail
	case renderedTail == "":
		return current.markdownPrefixRendered
	default:
		return current.markdownPrefixRendered + "\n\n" + renderedTail
	}
}

// renderNoticeBlock 渲染不会打断正文的系统提示。
func (m *model) renderNoticeBlock(current *block, width int) string {
	text := wrapPlain(ansi.Strip(current.text), max(1, width-4))
	return "  " + m.theme.faint.Render("• ") +
		m.theme.faint.Render(strings.ReplaceAll(text, "\n", "\n    "))
}

// renderErrorBlock 渲染轮次或订阅错误。
func (m *model) renderErrorBlock(current *block, width int) string {
	text := wrapPlain(ansi.Strip(current.text), max(1, width-4))
	rendered := "  " + m.theme.error.Render("✗ ") +
		m.theme.error.Render(strings.ReplaceAll(text, "\n", "\n    "))
	debug := ""
	if m.sessionID != "" {
		debug = "session " + m.sessionID
	}
	if current.turnID != "" {
		if debug != "" {
			debug += " · "
		}
		debug += "turn " + current.turnID
	}
	if debug == "" {
		return rendered
	}
	debug = wrapPlain(debug, max(1, width-4))
	return rendered + "\n    " + m.theme.faint.Render(
		strings.ReplaceAll(debug, "\n", "\n    "),
	)
}

// helpView 渲染快捷键帮助面板。
func (m *model) helpView() string {
	if !m.helpVisible {
		return ""
	}
	indent, cardWidth, contentWidth := composerLayout(m.width)
	// 面板和输入卡片共用同一套几何：同样的左右缩进、同样的外框宽度，上下
	// 叠在一起时左右边框对齐。内容按正文宽度裁，长行不会把边框顶出去。
	inner := max(1, contentWidth)
	truncate := func(value string) string {
		return ansi.Truncate(value, inner, "…")
	}
	lines := []string{
		truncate(m.theme.title.Render(textHelpTitle)),
		"",
		truncate(keyHelpLine("session", m.sessionID)),
		truncate(keyHelpLine("turn", emptyFallback(m.debugTurnID(), "-"))),
		truncate(keyHelpLine("log", emptyFallback(m.logPath, "-"))),
		"",
		truncate(keyHelpLine("enter", textHelpSend)),
		truncate(keyHelpLine("shift/alt+enter", textHelpNewline)),
		truncate(keyHelpLine("ctrl+v", textHelpImage)),
		truncate(keyHelpLine("/", textHelpSlash)),
		truncate(keyHelpLine("esc", textHelpStop)),
		truncate(keyHelpLine("tab", textHelpTab)),
		truncate(keyHelpLine("home / end", textHelpJump)),
		truncate(keyHelpLine("pgup / pgdown / wheel", textHelpScroll)),
		truncate(keyHelpLine("wheel on todos", textHelpPlan)),
		truncate(keyHelpLine("drag", textHelpCopy)),
		truncate(keyHelpLine("ctrl+c", textHelpQuit)),
	}
	// lipgloss 的 Width 不含边框：外框宽度 = Width + 2 条边线。
	panel := m.theme.help.
		Width(max(1, cardWidth-2)).
		Render(strings.Join(lines, "\n"))
	return prefixLines(panel, strings.Repeat(" ", indent))
}

// emptyFallback 在调试标识为空时返回占位文本。
func emptyFallback(value string, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// keyHelpLine 对齐帮助面板中的按键和说明。
func keyHelpLine(key string, description string) string {
	return fmt.Sprintf("  %-16s %s", key, description)
}

// statusView 渲染运行中的状态或排队提示。
func (m *model) statusView() string {
	return m.statusText(m.width)
}

// statusText 在给定宽度内渲染运行状态或排队提示。
func (m *model) statusText(width int) string {
	if m.helpVisible {
		return ""
	}
	lineWidth := max(1, width)

	switch {
	case m.compacting:
		line := m.theme.scrambleStatus(
			textStatusCompacting,
			m.runStep,
			m.thinkingWidth,
			m.scrambleLit(),
			m.stepStartStep,
		)
		return ansi.Truncate(line, lineWidth, "…")
	case m.starting:
		line := m.theme.scrambleStatus(
			textStatusStarting,
			m.runStep,
			m.thinkingWidth,
			m.scrambleLit(),
			m.stepStartStep,
		) + " " + m.theme.faint.Render(
			fmt.Sprintf(textStatusElapsedFormat, formatElapsedShort(
				time.Since(m.startedAt),
			)),
		)
		return ansi.Truncate(line, lineWidth, "…")
	case m.running:
		elapsed := formatElapsedShort(time.Since(m.startedAt))
		// 运行中不再印状态词：乱码本身就是「在动」的信号，右边跟耗时。
		line := m.theme.scrambleStatus(
			"",
			m.runStep,
			m.thinkingWidth,
			m.scrambleLit(),
			m.stepStartStep,
		) + " " + m.theme.faint.Render(
			fmt.Sprintf(textStatusElapsedFormat, elapsed),
		)
		if m.modelRetry != nil {
			separator := "  ·  "
			available := lineWidth - ansi.StringWidth(line) -
				ansi.StringWidth(separator)
			if available > 0 {
				label := fmt.Sprintf(
					textModelRetryAttempt,
					m.modelRetry.Attempt,
					m.modelRetry.MaxAttempts,
				)
				labelWidth := ansi.StringWidth(label)
				if labelWidth >= available {
					line += separator + m.theme.warning.Render(
						ansi.Truncate(label, available, "…"),
					)
				} else {
					line += separator + m.theme.warning.Render(label)
					delay := fmt.Sprintf(
						textModelRetryDelay,
						m.modelRetry.Delay,
					)
					line += m.theme.faint.Render(
						tailTruncate(delay, available-labelWidth),
					)
				}
			}
			return ansi.Truncate(line, lineWidth, "…")
		}
		return ansi.Truncate(line, lineWidth, "…")
	case m.queuedCount > 0:
		// 排队提示同样要卡在宽度内：状态行是这个固定栏里唯一会自己变宽的
		// 文字，一行超宽会让终端自动换行，把下面整块内容顶下去。
		return ansi.Truncate(m.theme.faint.Render(
			fmt.Sprintf(textQueuedStatusFormat, m.queuedCount),
		), lineWidth, "…")
	case m.completedElapsed > 0:
		completedAt := m.completedAt
		if completedAt.IsZero() {
			completedAt = time.Now()
		}
		return ansi.Truncate(
			m.turnSummaryLine(width, completedAt),
			lineWidth,
			"…",
		)
	default:
		return ""
	}
}

// turnSummaryLine 渲染轮次结束后的收尾统计。
//
// 左侧是"这轮做了什么"（工具数、失败数），右侧是"花了多久、什么时候结束"。
// 两段各自贴住左右边界，读起来是一块仪表而不是一句话。
func (m *model) turnSummaryLine(width int, finishedAt time.Time) string {
	tools := m.turnToolCount()
	facts := make([]string, 0, 2)
	if tools > 0 {
		facts = append(facts, fmt.Sprintf(textTurnToolsFormat, tools))
	}
	if failed := m.turnFailureCount(); failed > 0 {
		facts = append(facts, m.theme.error.Render(
			fmt.Sprintf(textTurnFailureFormat, failed),
		))
	}
	right := m.theme.faint.Render(fmt.Sprintf(
		textTurnElapsedFormat,
		formatDurationCompact(m.completedElapsed),
		finishedAt.Format("15:04"),
	))
	if len(facts) == 0 {
		return right
	}
	left := m.theme.muted.Render(strings.Join(facts, m.theme.faint.Render(" · ")))
	return alignRight(left, right, width)
}

// turnToolCount 统计最近一个轮次里的工具调用次数。
func (m *model) turnToolCount() int {
	count := 0
	for _, current := range m.blocks {
		if current.kind != blockTool {
			continue
		}
		if m.lastTurnID != "" && current.turnID != m.lastTurnID {
			continue
		}
		count++
	}
	return count
}

// turnFailureCount 统计最近一个轮次里失败的工具调用次数。
func (m *model) turnFailureCount() int {
	count := 0
	for _, current := range m.blocks {
		if current.kind != blockTool || current.toolResult == nil {
			continue
		}
		if !current.toolResult.IsError {
			continue
		}
		if m.lastTurnID != "" && current.turnID != m.lastTurnID {
			continue
		}
		count++
	}
	return count
}

// mcpStatusLingerTime 是 MCP 启动状态在加载完成后的停留时间。
const mcpStatusLingerTime = 5 * time.Second

// goalCompletedLingerTime 是完成态目标在面板上的停留时间。
//
// 目标做完值得看一眼结果和最后的步骤，但停久了会一直占着固定栏，所以到点
// 自动收起；需要回看时可以再敲 /goal。
const goalCompletedLingerTime = 8 * time.Second

// mcpStatusVisible 报告是否需要展示 MCP 启动状态。
func (m *model) mcpStatusVisible() bool {
	if m.mcpStatusDismissed {
		return false
	}
	return m.mcpLoading || m.mcpReadyServers > 0 || len(m.mcpFailures) > 0
}

// mcpStatusView 渲染输入框上方的 MCP 启动状态。
//
// 加载期间一直显示；加载完成后停留 mcpStatusLingerTime，发送消息则立即隐藏。
func (m *model) mcpStatusView(width int) string {
	if !m.mcpStatusVisible() {
		return ""
	}

	width = max(1, width)
	indent, _, contentWidth := composerLayout(width)
	prefix := strings.Repeat(" ", indent+2)
	prefixWidth := min(ansi.StringWidth(prefix), max(0, width-1))
	prefix = strings.Repeat(" ", prefixWidth)
	menuWidth := max(1, min(contentWidth, width-prefixWidth))

	if m.mcpLoading {
		frames := spinner.Dot.Frames
		indicator := frames[(m.runStep/2)%len(frames)]
		return prefix + m.theme.muted.Render(
			ansi.Truncate(indicator+" "+textMCPStatusLoading, menuWidth, "…"),
		)
	}

	lines := make([]string, 0, len(m.mcpFailures)+1)
	if m.mcpReadyServers > 0 {
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(
				fmt.Sprintf(textMCPStatusReady, m.mcpReadyServers, m.mcpTools),
				menuWidth,
				"…",
			),
		))
	}
	for _, failure := range m.mcpFailures {
		lines = append(lines, prefix+m.theme.error.Render(
			ansi.Truncate(
				fmt.Sprintf(textMCPStatusFailure, failure),
				menuWidth,
				"…",
			),
		))
	}
	return strings.Join(lines, "\n")
}

// tailTruncate 保留文本末尾并加省略号，让最新推理内容始终可见。
func tailTruncate(value string, width int) string {
	if width <= 0 {
		return ""
	}
	valueWidth := ansi.StringWidth(value)
	if valueWidth <= width {
		return value
	}
	if width == 1 {
		return "…"
	}
	return "…" + ansi.Cut(value, valueWidth-width+1, valueWidth)
}

// quitConfirmView 在输入卡片上方渲染「再按一次 ctrl+c 退出」的提示。
func (m *model) quitConfirmView(width int) string {
	if !m.quitPending {
		return ""
	}
	width = max(1, width)
	indent, _, contentWidth := composerLayout(width)
	prefix := strings.Repeat(" ", min(indent+2, max(0, width-1)))
	labelWidth := max(1, min(contentWidth, width-ansi.StringWidth(prefix)))
	return prefix + m.theme.warning.Render(
		ansi.Truncate(textQuitConfirmHint, labelWidth, "…"),
	)
}

// composerDock 渲染输入卡片及其下方对齐的模型信息。
func (m *model) composerDock() string {
	width := max(1, m.width)
	_, cardWidth, contentWidth := composerLayout(width)
	leftInset, _ := composerContentInsets(width)
	parts := make([]string, 0, 4)
	if hint := m.quitConfirmView(width); hint != "" {
		parts = append(parts, hint)
	}
	if status := m.mcpStatusView(width); status != "" {
		parts = append(parts, status)
	}
	if switcher := m.switcherView(width); switcher != "" {
		parts = append(parts, switcher)
	}
	if menu := m.slashMenuView(width); menu != "" {
		parts = append(parts, menu)
	}
	// 帮助面板贴在输入卡片上方，和切换器、斜杠菜单同一层。
	if help := m.helpView(); help != "" {
		parts = append(parts, help)
	}
	frame := m.composerFrame()
	if cardWidth < 6 {
		parts = append(parts, frame+"\n"+m.footerViewAt(width))
		return lipgloss.JoinVertical(lipgloss.Left, parts...)
	}
	footer := prefixLines(
		m.footerViewAt(contentWidth),
		strings.Repeat(" ", leftInset),
	)
	parts = append(parts, frame+"\n"+footer)
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

// composerFrame 渲染内缩的圆角输入卡片。
func (m *model) composerFrame() string {
	width := max(1, m.width)
	indent, cardWidth, contentWidth := composerLayout(width)
	if cardWidth < 6 {
		return m.composerCompactFrame(width)
	}

	body := m.composerContentLines(contentWidth)
	height := len(body)
	lines := make([]string, 0, height)
	for index := 0; index < height; index++ {
		line := ""
		if index < len(body) {
			line = body[index]
		}
		lines = append(lines, m.composerCardLine(line, contentWidth))
	}

	padding := strings.Repeat(" ", indent)
	edge := m.theme.composerEdge
	top := padding + m.composerTopLine(cardWidth, edge)
	bottom := padding + edge.Render(
		"╰"+strings.Repeat("─", cardWidth-2)+"╯",
	)
	return top + "\n" + padding + strings.Join(lines, "\n"+padding) +
		"\n" + bottom
}

// composerTopLine 渲染输入框的上边框。
func (m *model) composerTopLine(cardWidth int, edge lipgloss.Style) string {
	return edge.Render("╭" + strings.Repeat("─", cardWidth-2) + "╮")
}

// composerLayout 返回输入卡片的缩进、外框宽度和正文可用宽度。
func composerLayout(width int) (int, int, int) {
	width = max(1, width)
	indent := 0
	if width >= 12 {
		indent = min(composerIndent, max(0, (width-6)/2))
	}
	cardWidth := width - indent*2
	if cardWidth < 6 {
		return 0, width, width
	}
	return indent, cardWidth, max(1, cardWidth-4)
}

// composerContentInsets 返回输入卡片正文距离终端左右两侧的空格数。
//
// 状态行和输入框下方的模型信息都按这组留白对齐，让它们和正文共用同一条
// 左右基准线；极窄终端降级为无边框输入时不再保留额外空格。
func composerContentInsets(width int) (int, int) {
	indent, cardWidth, _ := composerLayout(width)
	if cardWidth < 6 {
		return 0, 0
	}
	return indent + 2, indent + 2
}

// composerCardLine 渲染卡片内的一行，并在内容两侧保留一格留白。
func (m *model) composerCardLine(line string, contentWidth int) string {
	line = ansi.Truncate(line, contentWidth, "")
	used := ansi.StringWidth(line)
	edge := m.theme.composerEdge
	return edge.Render("│") +
		" " + line +
		strings.Repeat(" ", max(1, contentWidth-used+1)) +
		edge.Render("│")
}

// composerCompactFrame 在极窄终端中降级为无边框输入行。
func (m *model) composerCompactFrame(width int) string {
	body := m.composerContentLines(width)
	height := len(body)
	lines := make([]string, 0, height)
	for index := 0; index < height; index++ {
		line := ""
		if index < len(body) {
			line = body[index]
		}
		line = ansi.Truncate(line, width, "")
		used := ansi.StringWidth(line)
		lines = append(lines, line+strings.Repeat(" ", max(0, width-used)))
	}
	return strings.Join(lines, "\n")
}

// composerContentLines 返回输入卡片正文的显示行。
//
// 会话被其他进程占用时整块正文换成锁定提示：此时输入框不接受输入，
// 也不渲染光标和待发送附件。
func (m *model) composerContentLines(width int) []string {
	if m.inputLocked() {
		return []string{m.theme.warning.Render(ansi.Truncate(
			textSessionOccupiedLine+textSessionOccupiedRetry,
			max(1, width),
			"…",
		))}
	}
	lines := append(m.composerAttachmentLines(), m.composerBodyLines()...)
	if m.switcherCreating {
		return append([]string{m.theme.muted.Render(textSwitcherDirectoryLabel)}, lines...)
	}
	return lines
}

// composerBodyLines 渲染输入框正文的可见行，包含反色光标。
//
// 输入框高度随内容增长，到 maxComposerLines 就停住；更多的行不额外插入省略
// 提示行，只把窗口移到结尾。光标被移动到窗口上方时窗口跟随光标，避免光标
// 落在看不见的行上。
func (m *model) composerBodyLines() []string {
	value := m.composer.Value()
	if value == "" {
		return m.composerPlaceholderLines()
	}
	visualLines := m.composerVisualLines(value, m.composer.Width())
	total := 0
	for _, wrapped := range visualLines {
		total += len(wrapped)
	}
	cursorRow, cursorColumn := m.composerCursorPosition(visualLines)

	if total <= maxComposerLines {
		return m.composerRenderRows(visualLines, 0, total, cursorRow, cursorColumn)
	}

	start := total - maxComposerLines
	if cursorRow >= 0 {
		start = min(start, cursorRow)
		if cursorRow > start+maxComposerLines-1 {
			start = cursorRow - maxComposerLines + 1
		}
	}
	return m.composerRenderRows(
		visualLines,
		start,
		min(total, start+maxComposerLines),
		cursorRow,
		cursorColumn,
	)
}

// composerRenderRows 只为可见窗口里的显示行生成样式和光标。
//
// 窗口之外的行不进入结果：长草稿的行数按内容长度增长，全部套上样式却只有
// 末尾几行会显示，粘贴进来的长文本每帧都要白算一遍。
func (m *model) composerRenderRows(
	visualLines [][]string,
	start int,
	end int,
	cursorRow int,
	cursorColumn int,
) []string {
	rows := make([]string, 0, max(0, end-start))
	rowIndex := 0
	for _, wrapped := range visualLines {
		for _, line := range wrapped {
			if rowIndex >= end {
				return rows
			}
			if rowIndex >= start {
				if rowIndex == cursorRow &&
					m.composer.Focused() &&
					!m.composer.Cursor.Blink {
					line = m.composerCursorLine(line, cursorColumn)
				} else {
					line = m.theme.text.Render(line)
				}
				rows = append(rows, line)
			}
			rowIndex++
		}
	}
	return rows
}

// composerPlaceholderLines 渲染空输入框中的占位提示，光标停在首字符上。
func (m *model) composerPlaceholderLines() []string {
	runes := []rune(textComposerPlaceholder)
	if !m.composer.Focused() || m.composer.Cursor.Blink {
		return []string{m.theme.faint.Render(textComposerPlaceholder)}
	}
	return []string{
		m.theme.text.Reverse(true).Render(string(runes[:1])) +
			m.theme.faint.Render(string(runes[1:])),
	}
}

// composerCursorPosition 返回光标在软换行后的显示行列。
func (m *model) composerCursorPosition(visualLines [][]string) (int, int) {
	cursorLine := m.composer.Line()
	info := m.composer.LineInfo()
	row := 0
	for index, wrapped := range visualLines {
		if index == cursorLine {
			row += min(max(0, info.RowOffset), max(0, len(wrapped)-1))
			return row, max(0, info.ColumnOffset)
		}
		row += len(wrapped)
	}
	return -1, 0
}

// composerCursorLine 在指定内容行插入反色光标。
func (m *model) composerCursorLine(line string, column int) string {
	runes := []rune(line)
	column = min(max(0, column), len(runes))
	before := string(runes[:column])
	cursor := " "
	after := ""
	if column < len(runes) {
		cursor = string(runes[column])
		after = string(runes[column+1:])
	}
	return m.theme.text.Render(before) +
		m.theme.text.Reverse(true).Render(cursor) +
		m.theme.text.Render(after)
}

// composerWrapCache 保存一次草稿软换行的结果。
type composerWrapCache struct {
	// value 是折行时使用的草稿原文。
	value string
	// width 是折行时使用的显示宽度。
	width int
	// rows 是折行后的显示行，按逻辑行分组。
	rows [][]string
}

// composerVisualLines 返回草稿的显示行；草稿和宽度都没变时复用上次结果。
//
// 固定栏每帧都要拿显示行，心跳、滚动、打字都会走到这里。整段草稿重新折行
// 的代价与草稿长度成正比（长文本粘贴后每帧几十毫秒），草稿不变时直接复用
// 才是每帧的成本上限。
func (m *model) composerVisualLines(value string, width int) [][]string {
	if m.composerWrap.rows != nil &&
		m.composerWrap.width == width &&
		m.composerWrap.value == value {
		return m.composerWrap.rows
	}
	rows := composerVisualLines(value, width)
	m.composerWrap = composerWrapCache{value: value, width: width, rows: rows}
	return rows
}

// composerVisualLines 按显示宽度拆分每个逻辑输入行。
//
// 换行规则必须与输入框内部实现（bubbles/textarea 的 wrap）一致，否则
// 行数、光标所在行和可视窗口会与实际内容错位，出现光标消失或跳动。
func composerVisualLines(value string, width int) [][]string {
	logicalLines := strings.Split(value, "\n")
	result := make([][]string, 0, len(logicalLines))
	for _, line := range logicalLines {
		wrapped := composerWrap([]rune(line), width)
		rows := make([]string, 0, len(wrapped))
		for _, row := range wrapped {
			rows = append(rows, string(row))
		}
		result = append(result, rows)
	}
	return result
}

// composerWrap 把一行文本按显示宽度拆成软换行后的若干行。
//
// 该函数复刻 bubbles/textarea 的内部换行：按空白断词，单词超宽时独占一行，
// 每个软换行行尾保留用于定位光标的空格。输入框的行数、光标列号都由它决定。
//
// 宽度分两笔记账，不在循环里重测累积内容：粘贴长文本时输入框每帧要重建好几次，
// 逐字符把整行、整词重新量一遍的成本按内容长度乘行宽上涨（实测 100 KB 单次重建
// 约 89 ms、16 万次分配，粘贴期间累积成秒级卡顿）。行宽只是累加；词宽按 grapheme
// cluster 分解，只有末尾那个可能还在成形的 cluster 需要重测。
func composerWrap(runes []rune, width int) [][]rune {
	width = max(1, width)
	var (
		// lines 是已经拆好的显示行。
		lines = [][]rune{{}}
		// word 是正在累积的当前单词。
		word = make([]rune, 0, len(runes))
		// row 是当前写入的显示行下标。
		row int
		// rowWidth 是当前显示行已有的显示宽度。
		rowWidth int
		// spaces 是当前累积的空白数量。
		spaces int
		// wordWidth 是当前单词已定稿部分的显示宽度。
		wordWidth int
		// wordSettled 是当前单词中已经定稿的 rune 数。
		wordSettled int
	)

	for _, current := range runes {
		if unicode.IsSpace(current) {
			spaces++
		} else {
			if len(word) == 0 {
				wordWidth, wordSettled = 0, 0
			}
			word = append(word, current)
			wordWidth, wordSettled = settleWordClusters(word, wordWidth, wordSettled)
		}
		wordDisplay := wordDisplayWidth(word, wordWidth, wordSettled)

		if spaces == 0 {
			// 单词超过整行宽度时另起一行，避免出现超宽行。
			last := word[len(word)-1]
			lastWidth := 1
			if last < 0x20 || last >= 0x7F {
				lastWidth = runewidth.RuneWidth(last)
			}
			if wordDisplay+lastWidth > width {
				if len(lines[row]) > 0 {
					row++
					lines = append(lines, []rune{})
					rowWidth = 0
				}
				lines[row] = append(lines[row], word...)
				rowWidth += wordDisplay
				word = nil
			}
			continue
		}

		if rowWidth+wordDisplay+spaces > width {
			row++
			lines = append(lines, []rune{})
			lines[row] = append(lines[row], word...)
			rowWidth = wordDisplay + spaces
			lines[row] = appendComposerSpaces(lines[row], spaces)
			spaces = 0
			word = nil
			continue
		}
		lines[row] = append(lines[row], word...)
		rowWidth += wordDisplay + spaces
		lines[row] = appendComposerSpaces(lines[row], spaces)
		spaces = 0
		word = nil
	}

	wordDisplay := wordDisplayWidth(word, wordWidth, wordSettled)
	if rowWidth+wordDisplay+spaces >= width {
		lines = append(lines, []rune{})
		row++
		lines[row] = append(lines[row], word...)
		// 行尾补一个空格，让光标可以停在软换行行的末尾。
		spaces++
		lines[row] = appendComposerSpaces(lines[row], spaces)
	} else {
		lines[row] = append(lines[row], word...)
		spaces++
		lines[row] = appendComposerSpaces(lines[row], spaces)
	}

	return lines
}

// wordDisplayWidth 返回当前单词的完整显示宽度。
func wordDisplayWidth(word []rune, settledWidth int, settled int) int {
	if len(word) == 0 {
		return 0
	}
	tail := word[min(settled, len(word)):]
	if len(tail) == 0 {
		return settledWidth
	}
	if len(tail) == 1 && tail[0] >= 0x20 && tail[0] < 0x7F {
		// 纯 ASCII 尾部不必进 uniseg，也省掉一次转字符串的分配。
		return settledWidth + 1
	}
	return settledWidth + uniseg.StringWidth(string(tail))
}

// settleWordClusters 把 word 末尾之前已成形的 cluster 计入宽度。
//
// 返回新的定稿宽度和定稿长度；剩下的尾部最多一个 cluster，由调用方连同后续
// rune 一起重测。追加到词尾的 rune 可能并入上一个 cluster（组合字符、ZWJ
// 序列），所以只有后面还有内容的 cluster 才能定稿。
func settleWordClusters(word []rune, width int, settled int) (int, int) {
	last := word[len(word)-1]
	if settled == len(word)-1 && last >= 0x20 && last < 0x7F {
		// 刚追加的可见 ASCII 字符自成 cluster 且宽度为 1，可以直接定稿：
		// 后续追加的组合字符宽度为 0，不会改变已经算好的这一段。
		return width + 1, settled + 1
	}
	rest := string(word[settled:])
	for len(rest) > 0 {
		cluster, next, clusterWidth, _ := uniseg.FirstGraphemeClusterInString(rest, -1)
		if len(next) == 0 {
			break
		}
		width += clusterWidth
		settled += utf8.RuneCountInString(cluster)
		rest = next
	}
	return width, settled
}

// appendComposerSpaces 在行尾追加指定数量的空格。
func appendComposerSpaces(line []rune, count int) []rune {
	for range max(0, count) {
		line = append(line, ' ')
	}
	return line
}

// footerView 渲染输入框下方的模型信息、目录和上下文占用。
func (m *model) footerView() string {
	return m.footerViewAt(m.width)
}

// footerViewAt 在指定宽度内渲染模型信息行和上下文占用行。
func (m *model) footerViewAt(width int) string {
	lines := []string{m.footerLine(width)}
	if contextLine := m.footerContextLine(width); contextLine != "" {
		lines = append(lines, contextLine)
	}
	return strings.Join(lines, "\n")
}

// footerLine 在指定宽度内渲染模型和右对齐的工作目录。
func (m *model) footerLine(width int) string {
	const (
		// statusGap 是模型信息和右侧工作目录之间的最少空白。
		statusGap = 2
		// minimumPathWidth 是保留工作目录可读性所需的最少字符宽度。
		minimumPathWidth = 4
	)
	width = max(1, width)
	modelLabel := m.modelName
	if modelLabel == "" {
		modelLabel = "egent"
	}
	left := ansi.Strip(modelLabel)
	leftWidth := ansi.StringWidth(left)

	location := strings.TrimSpace(m.workingDirectory)
	availablePath := width - leftWidth - statusGap
	if location == "" || availablePath < minimumPathWidth {
		return m.theme.faint.Render(ansi.Truncate(left, width, "…"))
	}
	path := ansi.Truncate(location, availablePath, "…")
	gap := width - leftWidth - ansi.StringWidth(path)
	return m.theme.faint.Render(left) +
		strings.Repeat(" ", gap) +
		m.theme.directory.Render(path)
}

// footerContextLine 渲染上下文占用行：左侧进度条和百分比，右侧当前分支。
func (m *model) footerContextLine(width int) string {
	const statusGap = 2
	width = max(1, width)
	branch := strings.TrimSpace(m.gitBranch)
	branchWidth := ansi.StringWidth(branch)
	if branchWidth > width {
		branch = ansi.Truncate(branch, width, "…")
		branchWidth = ansi.StringWidth(branch)
	}
	label := ""
	for _, candidate := range m.contextUsageLabels() {
		used := ansi.StringWidth(candidate)
		if branch != "" {
			used += branchWidth + statusGap
		}
		if used <= width {
			label = candidate
			break
		}
	}
	switch {
	case label == "" && branch == "":
		return ""
	case label == "":
		return strings.Repeat(" ", width-branchWidth) +
			m.theme.directory.Render(branch)
	}
	if branch == "" {
		return label
	}
	gap := width - ansi.StringWidth(label) - branchWidth
	return label + strings.Repeat(" ", max(statusGap, gap)) +
		m.theme.directory.Render(branch)
}

// contextUsageLabels 返回从完整到紧凑的上下文占用标签。
func (m *model) contextUsageLabels() []string {
	if m.contextWindow <= 0 {
		return nil
	}
	label := m.theme.faint.Render(textContextUsageLabel)
	if m.contextUsedTokens <= 0 {
		return []string{
			label + " " + m.contextProgressBar(0) + " " +
				m.theme.faint.Render("--"),
			m.theme.faint.Render(textContextUsageLabel + " --"),
		}
	}
	percent := max(0, min(
		100,
		(m.contextUsedTokens*100+m.contextWindow/2)/m.contextWindow,
	))
	style := m.contextUsageStyle(percent)
	usage := label + " " + m.contextProgressBar(percent) + " " +
		style.Render(fmt.Sprintf("%d%%", percent))
	compact := label + " " + style.Render(fmt.Sprintf("%d%%", percent))
	return []string{usage, compact}
}

// contextBarCellsFor 返回当前终端宽度下进度条的格数。
//
// 宽终端也只多给两格：再宽就更占地方了，相邻色差靠收窄明暗跨度来压。
func contextBarCellsFor(width int) int {
	return clamp(width/8, contextBarCells, contextBarCellsMax)
}

// contextProgressBar 返回按占用比例填充的上下文进度条。
//
// 已占用的格子从左到右由浅到深上色，色相仍按占用比例切换（过半转黄、
// 过八转红），保留原来的告警语义。
//
// 填充按整格推进：半格填充会和后面的空白格拼出「黑柱」，看起来像多画了一列。
func (m *model) contextProgressBar(percent int) string {
	percent = max(0, min(100, percent))
	cells := contextBarCellsFor(m.width)
	filled := min(cells, (percent*cells+50)/100)
	if percent > 0 && filled == 0 {
		filled = 1
	}

	base := m.contextUsageColor(percent)
	// 渐变铺在整条进度上，用量多少都能从浅走到深。
	ramp := gradientRamp(
		blendHex(base, "#ffffff", contextBarLightTint),
		blendHex(base, "#000000", contextBarDarkTint),
		cells,
	)
	var builder strings.Builder
	for index := 0; index < filled; index++ {
		builder.WriteString(
			lipgloss.NewStyle().
				Foreground(lipgloss.Color(ramp[index])).
				Render(contextBarFilled),
		)
	}
	if filled < cells {
		builder.WriteString(
			m.theme.faint.Render(strings.Repeat(contextBarEmpty, cells-filled)),
		)
	}
	return builder.String()
}

// contextUsageColor 根据占用比例返回进度条和百分比的强调色。
func (m *model) contextUsageColor(percent int) string {
	switch {
	case percent >= 80:
		return m.theme.colors.error
	case percent >= 50:
		return m.theme.colors.warning
	default:
		return m.theme.colors.success
	}
}

// contextUsageStyle 根据占用比例返回百分比的强调样式。
func (m *model) contextUsageStyle(percent int) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(m.contextUsageColor(percent)))
}

// runDotStyle 返回运行中状态点的呼吸样式。
func (m *model) runDotStyle() lipgloss.Style {
	return m.theme.runDot(m.runStep, runDotLevels())
}

// contentWidth 返回 transcript 块可用的内容宽度。
func (m *model) contentWidth() int {
	return max(1, m.width-transcriptGutter)
}

// formatElapsedShort 把耗时格式化为 m/s 单位的紧凑文本。
func formatElapsedShort(duration time.Duration) string {
	if duration < 0 {
		duration = 0
	}
	totalSeconds := int(duration / time.Second)
	switch {
	case totalSeconds < 60:
		return fmt.Sprintf("%ds", totalSeconds)
	case totalSeconds < 60*60:
		return fmt.Sprintf("%dm %ds", totalSeconds/60, totalSeconds%60)
	default:
		return fmt.Sprintf("%dh %dm", totalSeconds/3600, totalSeconds%3600/60)
	}
}

// formatElapsed 把运行时长格式化为紧凑的秒、分或小时文本。
func formatElapsed(duration time.Duration) string {
	if duration < 0 {
		duration = 0
	}
	totalSeconds := int(duration / time.Second)
	switch {
	case totalSeconds < 60:
		return fmt.Sprintf("%ds", totalSeconds)
	case totalSeconds < 60*60:
		return fmt.Sprintf("%dm %02ds", totalSeconds/60, totalSeconds%60)
	default:
		hours := totalSeconds / 3600
		minutes := totalSeconds % 3600 / 60
		seconds := totalSeconds % 60
		return fmt.Sprintf("%dh %02dm %02ds", hours, minutes, seconds)
	}
}

// indentLines 给每行非空文本添加同一前缀。
func indentLines(value string, prefix string) string {
	lines := strings.Split(value, "\n")
	for index, line := range lines {
		if line == "" {
			continue
		}
		lines[index] = prefix + line
	}
	return strings.Join(lines, "\n")
}

// wrapPlain 按终端显示宽度换行，并保留原有换行和 ANSI 样式。
func wrapPlain(value string, width int) string {
	if width < 1 {
		width = 1
	}
	lines := strings.Split(value, "\n")
	for index, line := range lines {
		if line == "" {
			continue
		}
		lines[index] = ansi.Hardwrap(line, width, true)
	}
	return strings.Join(lines, "\n")
}

// appendCursor 在渲染结果的最后一个非空行末尾追加流式光标。
func appendCursor(value string, cursor string) string {
	if value == "" {
		return cursor
	}
	lines := strings.Split(value, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		if strings.TrimSpace(ansi.Strip(lines[index])) == "" {
			continue
		}
		lines[index] = trimStyledRight(lines[index]) + cursor
		break
	}
	return strings.Join(lines, "\n")
}
