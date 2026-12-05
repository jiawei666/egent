package tui

import (
	"fmt"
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

// welcomeShortcut 是欢迎页提示框里的一行按键说明。
type welcomeShortcut struct {
	// keys 是按键组合名称。
	keys string
	// description 是按键的作用。
	description string
}

// welcomeShortcuts 按使用频率列出欢迎页展示的按键操作。
var welcomeShortcuts = []welcomeShortcut{
	{keys: "/", description: textWelcomeShortcutSlash},
	{keys: "tab", description: textWelcomeShortcutTab},
	{keys: "enter", description: textWelcomeShortcutEnter},
	{keys: "esc", description: textWelcomeShortcutEsc},
	{keys: "ctrl+c", description: textWelcomeShortcutQuit},
}

// welcomeShortcutBox 渲染欢迎页的快捷键方框；放不下时退回单行提示。
//
// 方框宽度跟输入卡片一致，左右边框正好和输入框对齐。
func (m *model) welcomeShortcutBox(width int) string {
	box := m.renderWelcomeShortcutBox(width)
	if lipgloss.Width(box) <= width {
		return box
	}
	return m.theme.faint.Render(truncateWelcomeText(textWelcomeHint, width))
}

// renderWelcomeShortcutBox 复用帮助面板的边框，渲染按键说明方框。
func (m *model) renderWelcomeShortcutBox(width int) string {
	keysWidth := 0
	for _, shortcut := range welcomeShortcuts {
		keysWidth = max(keysWidth, lipgloss.Width(shortcut.keys))
	}
	// 边框占两列、左右内边距各占一列，内容按剩余宽度补齐。
	inner := max(1, width-4)
	lines := make([]string, 0, len(welcomeShortcuts)+1)
	lines = append(lines, m.theme.muted.Bold(true).Render(textWelcomeShortcutsTitle))
	for _, shortcut := range welcomeShortcuts {
		keys := m.theme.faint.Render(
			fmt.Sprintf("%-*s", keysWidth, shortcut.keys),
		)
		description := m.theme.muted.Render(shortcut.description)
		lines = append(lines, keys+"  "+description)
	}
	for index, line := range lines {
		if padding := inner - lipgloss.Width(line); padding > 0 {
			lines[index] = line + strings.Repeat(" ", padding)
		}
	}
	return m.theme.help.Render(strings.Join(lines, "\n"))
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
