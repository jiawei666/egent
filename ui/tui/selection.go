package tui

import (
	"log/slog"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const (
	// selectionReverseOn 开启反色，用于显示当前文本选择。
	selectionReverseOn = "\x1b[7m"
	// selectionReverseOff 只关闭反色，不覆盖选择范围外已有的文字样式。
	selectionReverseOff = "\x1b[27m"
)

// selectionPoint 是界面内容中的一个文本位置。
type selectionPoint struct {
	// line 是显示内容（transcript 后接固定栏）中的行号，与视口偏移无关。
	//
	// transcript 的行号是滚动内容坐标；固定栏的行号紧接着 transcript 之后，
	// 不随滚动变化。
	line int
	// column 是终端显示列，从零开始。
	column int
}

// textSelection 保存鼠标拖选的锚点、当前焦点和拖动状态。
//
// 位置记录在滚动内容内的行列上而不是屏幕行列上：滚动只改变视口偏移，
// 高亮因此始终跟着选中文字移动，不会钉在原来的屏幕位置。
type textSelection struct {
	// anchor 是按下鼠标时的固定位置。
	anchor selectionPoint
	// focus 是当前拖动到的位置。
	focus selectionPoint
	// dragging 表示鼠标左键仍处于按下状态。
	dragging bool
	// moved 表示拖动过程中焦点离开过锚点。
	moved bool
}

// bounds 返回规范化后的选择起止位置。
func (current textSelection) bounds() (selectionPoint, selectionPoint, bool) {
	if !current.moved {
		return selectionPoint{}, selectionPoint{}, false
	}
	start := current.anchor
	end := current.focus
	if selectionPointLess(end, start) {
		start, end = end, start
	}
	if start == end {
		return selectionPoint{}, selectionPoint{}, false
	}
	return start, end, true
}

// selectionPointLess 按行号和列号比较两个文本位置。
func selectionPointLess(left selectionPoint, right selectionPoint) bool {
	if left.line != right.line {
		return left.line < right.line
	}
	return left.column < right.column
}

// handleMouse 处理 transcript 滚轮和界面文本选择。
func (m *model) handleMouse(message tea.MouseMsg) tea.Cmd {
	switch message.Button {
	case tea.MouseButtonWheelUp,
		tea.MouseButtonWheelDown,
		tea.MouseButtonWheelLeft,
		tea.MouseButtonWheelRight:
		// 指针停在目标面板上时，滚轮先交给步骤窗口：面板高度固定，
		// 步骤多出来的部分只能靠它翻看。
		if m.scrollPlanPanelOnWheel(message) {
			return nil
		}
		var command tea.Cmd
		m.viewport, command = m.viewport.Update(message)
		return command
	}

	switch message.Action {
	case tea.MouseActionPress:
		if message.Button != tea.MouseButtonLeft {
			return nil
		}
		point, ok := m.mouseSelectionPoint(message.X, message.Y, false)
		if !ok {
			m.selection = textSelection{}
			return nil
		}
		m.selection = textSelection{
			anchor:   point,
			focus:    point,
			dragging: true,
		}

	case tea.MouseActionMotion:
		if !m.selection.dragging ||
			(message.Button != tea.MouseButtonLeft &&
				message.Button != tea.MouseButtonNone) {
			return nil
		}
		point, ok := m.mouseSelectionPoint(message.X, message.Y, true)
		if !ok {
			return nil
		}
		if point != m.selection.focus {
			m.selection.focus = point
			m.selection.moved = true
		}

	case tea.MouseActionRelease:
		if !m.selection.dragging {
			return nil
		}
		if point, ok := m.mouseSelectionPoint(message.X, message.Y, true); ok {
			if point != m.selection.focus {
				m.selection.focus = point
				m.selection.moved = true
			}
		}
		m.selection.dragging = false
		start, end, ok := m.selection.bounds()
		if !ok {
			m.selection = textSelection{}
			return nil
		}
		text := m.selectedText(m.displayContent(), start, end)
		if strings.TrimSpace(text) == "" || m.writeClipboard == nil {
			return nil
		}
		if err := m.writeClipboard(text); err != nil {
			slog.Error(
				"tui copy selection failed",
				"session_id", m.sessionID,
				"characters", len(text),
				"error", err,
			)
		}
	}
	return nil
}

// scrollPlanPanelOnWheel 把落在清单块上的滚轮事件交给条目窗口。
//
// 只要指针停在清单上就吃掉这个滚轮，哪怕清单已经滚到头：否则滚到边界之后
// 再滚一下，滚的就是身后的 transcript，读清单的手感会突然跳到别处。
func (m *model) scrollPlanPanelOnWheel(message tea.MouseMsg) bool {
	if len(m.todos) == 0 || !m.mouseOnPlanPanel(message.Y) {
		return false
	}
	delta := 1
	switch message.Button {
	case tea.MouseButtonWheelUp:
		delta = -1
	case tea.MouseButtonWheelDown:
	default:
		return false
	}
	if m.planScroll(delta) {
		m.relayout()
	}
	return true
}

// mouseOnPlanPanel 报告屏幕行是否落在清单块上。
//
// 固定栏自上而下是：分隔空行，然后是目标行和紧随其后的清单条目——有目标时
// 清单不单独起标题，所以清单紧接在目标行下面。
func (m *model) mouseOnPlanPanel(y int) bool {
	planHeight := m.planPanelHeight()
	if planHeight == 0 {
		return false
	}
	// 固定栏第一行是分隔空行，清单从目标行数之后开始。
	start := 1 + m.goalPanelHeight()
	offset := y - m.viewportRows()
	return offset >= start && offset < start+planHeight
}

// mouseSelectionPoint 把终端坐标转换为滚动内容中的文本位置。
func (m *model) mouseSelectionPoint(
	x int,
	y int,
	allowScroll bool,
) (selectionPoint, bool) {
	width := m.width
	height := m.height
	if width <= 0 || height <= 0 {
		return selectionPoint{}, false
	}
	if !allowScroll &&
		(x < 0 || x > width || y < 0 || y >= height) {
		return selectionPoint{}, false
	}

	if allowScroll {
		switch {
		case y < 0:
			m.viewport.ScrollUp(1)
			y = 0
		case y >= height:
			m.viewport.ScrollDown(1)
			y = height - 1
		}
	}
	x = min(max(0, x), width)
	y = min(max(0, y), height-1)
	line := 0
	switch {
	case y < m.viewportRows():
		// 视口内的行跟着滚动偏移走。
		line = m.viewport.YOffset + y
		if line < 0 || line >= m.transcriptLines() {
			return selectionPoint{}, false
		}
	default:
		// 视口下方是固定栏：行号接在 transcript 之后，不随滚动变化。
		line = m.transcriptLines() + (y - m.viewportRows())
		if line >= m.displayContentLines() {
			return selectionPoint{}, false
		}
	}
	return selectionPoint{line: line, column: x}, true
}

// viewportRows 返回视口真正占用的屏幕行数。
//
// 视口始终渲染满高度（历史不足一屏时多出的空行留在视口内部），固定栏紧接
// 在它后面，所以这里就是视口高度本身。
func (m *model) viewportRows() int {
	return max(0, m.viewport.Height)
}

// transcriptLines 返回 transcript 的显示行数。
func (m *model) transcriptLines() int {
	return strings.Count(m.transcript, "\n") + 1
}

// chromeLines 返回固定栏的显示行数。
func (m *model) chromeLines() int {
	if m.chrome == "" {
		return 0
	}
	return strings.Count(m.chrome, "\n") + 1
}

// displayContentLines 返回可选择内容的总行数（transcript 后接固定栏）。
func (m *model) displayContentLines() int {
	return m.transcriptLines() + m.chromeLines()
}

// displayContent 返回可选择内容的完整文本：transcript 后接固定栏。
func (m *model) displayContent() string {
	if m.chrome == "" {
		return m.transcript
	}
	return m.transcript + "\n" + m.chrome
}

// selectedText 提取选择范围内的纯文本，不包含终端样式。
func (m *model) selectedText(
	source string,
	start selectionPoint,
	end selectionPoint,
) string {
	lines := strings.Split(source, "\n")
	if len(lines) == 0 {
		return ""
	}
	start.line = min(max(0, start.line), len(lines)-1)
	end.line = min(max(start.line, end.line), len(lines)-1)
	width := max(0, m.width)
	segments := make([]string, 0, end.line-start.line+1)
	for line := start.line; line <= end.line; line++ {
		left := 0
		right := width
		if line == start.line {
			left = start.column
		}
		if line == end.line {
			right = end.column
		}
		left = min(max(0, left), width)
		right = min(max(0, right), width)
		segment := ansi.Cut(ansi.Strip(lines[line]), left, right)
		if line != end.line {
			segment = strings.TrimRight(segment, " \t")
		}
		segments = append(segments, segment)
	}
	return strings.TrimRight(strings.Join(segments, "\n"), " \t\r\n")
}

// applySelection 在完整界面副本上应用当前选择高亮。
func (m *model) applySelection(source string) string {
	start, end, ok := m.selectionScreenBounds()
	if !ok {
		return source
	}
	lines := strings.Split(source, "\n")
	if len(lines) == 0 {
		return source
	}
	start.line = min(max(0, start.line), len(lines)-1)
	end.line = min(max(start.line, end.line), len(lines)-1)
	width := max(0, m.width)
	for line := start.line; line <= end.line; line++ {
		left := 0
		right := width
		if line == start.line {
			left = start.column
		}
		if line == end.line {
			right = end.column
		}
		left = min(max(0, left), width)
		right = min(max(0, right), width)
		if left < right {
			lines[line] = highlightSelection(lines[line], left, right)
		}
	}
	return strings.Join(lines, "\n")
}

// displayLineToScreen 把显示内容行号换成当前屏幕行号。
//
// transcript 行要加上视口偏移，落在视口外时返回 -1；固定栏行从视口下沿开始，
// 不随滚动变化。
func (m *model) displayLineToScreen(line int, transcriptLines int) int {
	if line < transcriptLines {
		screen := line - m.viewport.YOffset
		if screen < 0 || screen >= m.viewport.Height {
			return -1
		}
		return screen
	}
	if m.chrome == "" {
		return -1
	}
	return m.viewportRows() + (line - transcriptLines)
}

// selectionScreenBounds 把内容坐标的选择范围映射成当前屏幕行。
//
// 选择记录在显示内容（transcript + 固定栏）的行号上，视口偏移只决定 transcript
// 画在第几行，因此滚动时高亮始终跟着文字。选到视口外的 transcript 行被裁掉；
// 固定栏不滚动，永远按它自己的屏幕行计算。
func (m *model) selectionScreenBounds() (selectionPoint, selectionPoint, bool) {
	start, end, ok := m.selection.bounds()
	if !ok {
		return selectionPoint{}, selectionPoint{}, false
	}
	if m.viewport.Height <= 0 {
		return selectionPoint{}, selectionPoint{}, false
	}
	transcriptLines := m.transcriptLines()

	firstScreen := -1
	lastScreen := -1
	for line := start.line; line <= end.line; line++ {
		screen := m.displayLineToScreen(line, transcriptLines)
		if screen < 0 {
			continue
		}
		if firstScreen < 0 {
			firstScreen = screen
		}
		lastScreen = screen
	}
	if firstScreen < 0 {
		return selectionPoint{}, selectionPoint{}, false
	}

	first := selectionPoint{line: firstScreen, column: 0}
	last := selectionPoint{line: lastScreen, column: max(0, m.width)}
	// 起止行仍在屏幕上时保留原始列，其余方向按整行处理。
	if screen := m.displayLineToScreen(start.line, transcriptLines); screen == firstScreen {
		first.column = start.column
	}
	if screen := m.displayLineToScreen(end.line, transcriptLines); screen == lastScreen {
		last.column = end.column
	}
	return first, last, true
}

// highlightSelection 用反色标记指定显示列范围，同时保留原有 ANSI 样式。
func highlightSelection(value string, left int, right int) string {
	if right <= left {
		return value
	}
	var output strings.Builder
	var state byte
	column := 0
	highlighted := false
	for len(value) > 0 {
		sequence, width, consumed, nextState := ansi.DecodeSequence(
			value,
			state,
			nil,
		)
		if consumed <= 0 {
			output.WriteString(value)
			break
		}
		value = value[consumed:]
		state = nextState

		if width > 0 {
			selected := column < right && column+width > left
			if selected && !highlighted {
				output.WriteString(selectionReverseOn)
				highlighted = true
			}
			if !selected && highlighted {
				output.WriteString(selectionReverseOff)
				highlighted = false
			}
			column += width
		}
		output.WriteString(sequence)
		if highlighted && width == 0 && isSGRSequence(sequence) {
			// SGR 可能重置反色；每个样式切换后重新开启，保证整段选择连续。
			output.WriteString(selectionReverseOn)
		}
	}
	if highlighted {
		output.WriteString(selectionReverseOff)
	}
	return output.String()
}

// isSGRSequence 判断一个 ANSI 序列是否用于切换文字样式。
func isSGRSequence(sequence string) bool {
	return strings.HasPrefix(sequence, "\x1b[") && strings.HasSuffix(sequence, "m")
}
