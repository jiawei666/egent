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

const (
	// welcomeShortcutGap 是按键列与说明之间的间隔。
	welcomeShortcutGap = "  "
	// welcomeShortcutGapWidth 是上面那段间隔的可见宽度。
	welcomeShortcutGapWidth = 2
	// welcomeShortcutBoxFrame 是方框边框和左右内边距占用的列数。
	welcomeShortcutBoxFrame = 4
)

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
// 方框只占内容需要的宽度并整体居中，不铺满输入卡片：说明文字本来就不多，
// 撑满整行的大框会把欢迎页压得又空又偏。
func (m *model) welcomeShortcutBox(width int) string {
	content := welcomeShortcutContentWidth()
	if content+welcomeShortcutBoxFrame > width {
		return centerWelcomeLines(
			m.theme.faint.Render(truncateWelcomeText(textWelcomeHint, width)),
			width,
		)
	}
	return centerWelcomeLines(m.renderWelcomeShortcutBox(content), width)
}

// welcomeShortcutContentWidth 返回快捷键方框正文的自然宽度。
//
// 取最长一行：按键列、间隔和说明。标题行比正文窄，按宽度居中排进方框。
func welcomeShortcutContentWidth() int {
	keysWidth := 0
	for _, shortcut := range welcomeShortcuts {
		keysWidth = max(keysWidth, lipgloss.Width(shortcut.keys))
	}
	content := 0
	for _, shortcut := range welcomeShortcuts {
		content = max(content, keysWidth+welcomeShortcutGapWidth+
			lipgloss.Width(shortcut.description))
	}
	return content
}

// renderWelcomeShortcutBox 复用帮助面板的边框，按自然宽度渲染按键说明方框。
func (m *model) renderWelcomeShortcutBox(contentWidth int) string {
	contentWidth = max(1, contentWidth)
	keysWidth := 0
	for _, shortcut := range welcomeShortcuts {
		keysWidth = max(keysWidth, lipgloss.Width(shortcut.keys))
	}
	lines := make([]string, 0, len(welcomeShortcuts)+1)
	lines = append(lines, m.welcomeShortcutTitle(contentWidth))
	for _, shortcut := range welcomeShortcuts {
		keys := m.theme.faint.Render(
			fmt.Sprintf("%-*s", keysWidth, shortcut.keys),
		)
		description := m.theme.muted.Render(shortcut.description)
		lines = append(lines, keys+welcomeShortcutGap+description)
	}
	for index, line := range lines {
		if padding := contentWidth - lipgloss.Width(line); padding > 0 {
			lines[index] = line + strings.Repeat(" ", padding)
		}
	}
	return m.theme.help.Render(strings.Join(lines, "\n"))
}

// welcomeShortcutTitle 渲染方框内居中的标题行。
func (m *model) welcomeShortcutTitle(contentWidth int) string {
	title := m.theme.muted.Bold(true).Render(textWelcomeShortcutsTitle)
	left := max(0, (contentWidth-lipgloss.Width(title))/2)
	return strings.Repeat(" ", left) + title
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
