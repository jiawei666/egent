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

// selectionPoint 是完整终端界面中的屏幕位置。
type selectionPoint struct {
	// line 是从终端界面顶部开始的行号。
	line int
	// column 是终端显示列，从零开始。
	column int
}

// textSelection 保存鼠标拖选的锚点、当前焦点和拖动状态。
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
		text := m.selectedText(m.viewBase(), start, end)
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

// mouseSelectionPoint 把终端坐标转换为完整界面中的屏幕位置。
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

	lineCount := strings.Count(m.viewBase(), "\n") + 1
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
	if y < 0 || y >= lineCount {
		return selectionPoint{}, false
	}
	return selectionPoint{line: y, column: x}, true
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
	start, end, ok := m.selection.bounds()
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
