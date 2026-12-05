package tui

import (
	"fmt"
	"io"
	"strings"
)

const (
	// farewellWidth 是取不到终端宽度时告别页使用的默认宽度。
	farewellWidth = 80
	// farewellLabelWidth 是告别页标签列的宽度，取最长标签的长度。
	farewellLabelWidth = 10
	// farewellIndent 是告别页信息行的左侧缩进。
	farewellIndent = "  "
)

// writeFarewell 在退出后打印告别页。
//
// 程序退出备用屏幕后标准输出才重新属于终端，此时写入的内容会留在用户
// 结束 egent 的位置，和 crush 之类的工具一样作为一次运行的结尾。
func (m *model) writeFarewell(out io.Writer) {
	if out == nil {
		return
	}
	width := m.width
	if width <= 0 {
		width = farewellWidth
	}
	fmt.Fprint(out, m.farewellView(width))
}

// farewellView 渲染告别页正文：字标、感谢语和本会话的去处。
//
// 会话还没真正创建（懒创建的空界面）时只打印字标和感谢语，不给出无法
// 兑现的续接提示。
func (m *model) farewellView(width int) string {
	width = max(1, width)
	lines := []string{
		"",
		m.welcomeLogo(width),
		"",
		farewellIndent + m.theme.text.Render(textFarewellThanks),
	}
	rows := make([]string, 0, 3)
	if m.sessionID != "" {
		rows = append(rows, m.farewellRow(textFarewellSessionLabel, m.sessionTitle, width))
		rows = append(rows, m.farewellRow(textFarewellSessionIDLabel, m.sessionID, width))
		rows = append(rows, m.farewellRow(textFarewellResumeLabel, textFarewellResume, width))
	}
	if len(rows) > 0 {
		lines = append(lines, "")
		lines = append(lines, rows...)
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n") + "\n"
}

// farewellRow 渲染告别页的一行「标签 + 取值」，取值按终端宽度截断。
func (m *model) farewellRow(name string, value string, width int) string {
	label := m.theme.muted.Bold(true).Render(
		fmt.Sprintf("%-*s", farewellLabelWidth, name),
	)
	valueWidth := max(1, width-farewellLabelWidth-len(farewellIndent)-2)
	return farewellIndent + label + "  " +
		m.theme.text.Render(truncateWelcomeText(value, valueWidth))
}
