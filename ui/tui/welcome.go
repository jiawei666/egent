package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// welcomeWideLogo 是宽屏欢迎页使用的六行 egent 字符字标。
var welcomeWideLogo = []string{
	"███████╗ ██████╗ ███████╗███╗   ██╗████████╗",
	"██╔════╝██╔════╝ ██╔════╝████╗  ██║╚══██╔══╝",
	"█████╗  ██║  ███╗█████╗  ██╔██╗ ██║   ██║",
	"██╔══╝  ██║   ██║██╔══╝  ██║╚██╗██║   ██║",
	"███████╗╚██████╔╝███████╗██║ ╚████║   ██║",
	"╚══════╝ ╚═════╝ ╚══════╝╚═╝  ╚═══╝   ╚═╝",
}

// welcomeCompactLogo 是窄屏欢迎页使用的三行 egent 字符标记。
var welcomeCompactLogo = []string{
	"▄▄▄",
	"███  egent",
	"▀▀▀",
}

// welcomeLogo 渲染适配可用宽度的欢迎页字标。
func (m *model) welcomeLogo(width int) string {
	wide := m.styleWelcomeLogo(welcomeWideLogo, []lipgloss.Style{
		m.theme.title,
		m.theme.title,
		m.logoStyle(m.theme.colors.secondary),
		m.logoStyle(m.theme.colors.secondary),
		m.logoStyle(m.theme.colors.accent),
		m.logoStyle(m.theme.colors.accent),
	})
	if lipgloss.Width(wide) <= width {
		return centerWelcomeLines(wide, width)
	}

	compact := m.styleWelcomeLogo(welcomeCompactLogo, []lipgloss.Style{
		m.logoStyle(m.theme.colors.secondary),
		m.theme.title,
		m.logoStyle(m.theme.colors.accent),
	})
	if lipgloss.Width(compact) <= width {
		return centerWelcomeLines(compact, width)
	}

	return centerWelcomeLines(m.theme.title.Render("egent"), width)
}

// logoStyle 创建指定颜色的字标样式。
func (m *model) logoStyle(color string) lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color(color)).
		Bold(true)
}

// styleWelcomeLogo 逐行给字标着色并拼接为多行文本。
func (m *model) styleWelcomeLogo(lines []string, styles []lipgloss.Style) string {
	rendered := make([]string, len(lines))
	for index, line := range lines {
		rendered[index] = styles[index].Render(line)
	}
	return strings.Join(rendered, "\n")
}

// centerWelcomeLines 把多行字标整体居中，并去掉右侧空白。
func centerWelcomeLines(value string, width int) string {
	lines := strings.Split(value, "\n")
	maxWidth := 0
	for index, line := range lines {
		lines[index] = strings.TrimRight(line, " ")
		maxWidth = max(maxWidth, lipgloss.Width(lines[index]))
	}
	left := max(0, (width-maxWidth)/2)
	padding := strings.Repeat(" ", left)
	for index := range lines {
		lines[index] = padding + lines[index]
	}
	return strings.Join(lines, "\n")
}

// prefixLines 给多行文本的每一行加上固定前缀。
func prefixLines(value string, prefix string) string {
	return prefix + strings.ReplaceAll(value, "\n", "\n"+prefix)
}

// truncateWelcomeText 按终端可见宽度截断欢迎页说明文字。
func truncateWelcomeText(value string, width int) string {
	return ansi.Truncate(value, max(1, width), "…")
}
