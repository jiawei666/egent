// Package tui 提供基于 Bubble Tea 的终端交互界面。
package tui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
)

// trailingANSIPattern 匹配文本末尾的 CSI 或 OSC 控制序列。
var trailingANSIPattern = regexp.MustCompile(
	`(?:\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07]*(?:\x07|\x1b\\))$`,
)

const (
	// colorCharple 是 CharmTone 主色。
	colorCharple = "#6B50FF"
	// colorDolly 是 CharmTone 副色。
	colorDolly = "#FF60FF"
	// colorBok 是 CharmTone 辅助青色。
	colorBok = "#68FFD6"
	// colorJulep 是成功和新增状态色。
	colorJulep = "#00FFB2"
	// colorSriracha 是错误和删除状态色。
	colorSriracha = "#EB4268"
	// colorMustard 是等待和警告状态色。
	colorMustard = "#F5EF34"
)

// palette 保存当前背景模式下的语义颜色。
type palette struct {
	// primary 是品牌主色。
	primary string
	// secondary 是品牌副色。
	secondary string
	// accent 是辅助强调色。
	accent string
	// text 是正文颜色。
	text string
	// muted 是次要文本颜色。
	muted string
	// faint 是更弱的辅助文本颜色。
	faint string
	// success 是成功状态颜色。
	success string
	// error 是错误状态颜色。
	error string
	// warning 是警告状态颜色。
	warning string
	// border 是分割线和边框颜色。
	border string
	// composerBorder 是输入框卡片边框颜色。
	composerBorder string
	// diffAddSurface 是新增行的底色。
	diffAddSurface string
	// diffRemoveSurface 是删除行的底色。
	diffRemoveSurface string
	// diffContextSurface 是 diff 上下文行的底色。
	diffContextSurface string
	// codeSurface 是行内代码和代码块的背景色。
	codeSurface string
	// markdownHeading1 是 Markdown 一级标题的低饱和色。
	markdownHeading1 string
	// markdownHeading2 是 Markdown 二级标题的低饱和色。
	markdownHeading2 string
	// markdownHeading3 是 Markdown 三级标题的低饱和色。
	markdownHeading3 string
	// markdownStrong 是 Markdown 粗体的低饱和色。
	markdownStrong string
	// markdownCode 是 Markdown 行内代码的低饱和色。
	markdownCode string
	// markdownLink 是 Markdown 链接文字的低饱和色。
	markdownLink string
	// markdownQuote 是 Markdown 引用的低饱和色。
	markdownQuote string
}

// currentPalette 根据终端背景选择深色或浅色语义色。
func currentPalette() palette {
	if lipgloss.HasDarkBackground() {
		return palette{
			primary:            colorCharple,
			secondary:          colorDolly,
			accent:             colorBok,
			text:               "#ECEBF0",
			muted:              "#BFBCC8",
			faint:              "#8D8996",
			success:            colorJulep,
			error:              colorSriracha,
			warning:            colorMustard,
			border:             "#3A3943",
			composerBorder:     "#4A4658",
			diffAddSurface:     "#173B2C",
			diffRemoveSurface:  "#3C2025",
			diffContextSurface: "#25262D",
			codeSurface:        "#17161D",
			markdownHeading1:   "#B7C4D6",
			markdownHeading2:   "#A9BCCB",
			markdownHeading3:   "#B8C1B6",
			markdownStrong:     "#D2C4A8",
			markdownCode:       "#A7C8BE",
			markdownLink:       "#A5BCD3",
			markdownQuote:      "#A9C0AE",
		}
	}
	return palette{
		primary:            "#5438E8",
		secondary:          "#C026C4",
		accent:             "#007A69",
		text:               "#24232B",
		muted:              "#676471",
		faint:              "#8B8794",
		success:            "#007A4D",
		error:              "#B52342",
		warning:            "#8A6500",
		border:             "#D5D2DC",
		composerBorder:     "#D6D1DF",
		diffAddSurface:     "#E9F7EF",
		diffRemoveSurface:  "#FCEAEC",
		diffContextSurface: "#F5F4F7",
		codeSurface:        "#F1EFF6",
		markdownHeading1:   "#52627A",
		markdownHeading2:   "#596B70",
		markdownHeading3:   "#5E6653",
		markdownStrong:     "#6B5A3E",
		markdownCode:       "#34645A",
		markdownLink:       "#44627B",
		markdownQuote:      "#41634E",
	}
}

// theme 保存界面各区域的 Lip Gloss 样式。
type theme struct {
	// colors 是当前语义色板。
	colors palette
	// title 是品牌标题样式。
	title lipgloss.Style
	// prompt 是用户输入提示符样式。
	prompt lipgloss.Style
	// user 是用户消息样式。
	user lipgloss.Style
	// text 是正文样式。
	text lipgloss.Style
	// muted 是次要文本样式。
	muted lipgloss.Style
	// faint 是更弱的辅助文本样式。
	faint lipgloss.Style
	// directory 是工作目录路径样式。
	directory lipgloss.Style
	// success 是成功状态样式。
	success lipgloss.Style
	// error 是错误状态样式。
	error lipgloss.Style
	// warning 是警告状态样式。
	warning lipgloss.Style
	// tool 是工具标题样式。
	tool lipgloss.Style
	// toolMeta 是工具耗时和统计样式。
	toolMeta lipgloss.Style
	// border 是分割线样式。
	border lipgloss.Style
	// composerEdge 是输入框卡片边框样式。
	composerEdge lipgloss.Style
	// diffAdd 是新增行样式。
	diffAdd lipgloss.Style
	// diffRemove 是删除行样式。
	diffRemove lipgloss.Style
	// diffContext 是 diff 上下文行样式。
	diffContext lipgloss.Style
	// diffLineNumber 是 diff 行号样式。
	diffLineNumber lipgloss.Style
	// help 是帮助面板样式。
	help lipgloss.Style
}

// newTheme 创建基于 CharmTone 的界面样式。
func newTheme() theme {
	colors := currentPalette()
	return theme{
		colors: colors,
		title: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.primary)).
			Bold(true),
		prompt: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.primary)).
			Bold(true),
		user: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Bold(true),
		text: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)),
		muted: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.muted)),
		faint: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.faint)),
		directory: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.accent)),
		success: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.success)),
		error: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.error)),
		warning: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.warning)),
		tool: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Bold(true),
		toolMeta: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.muted)),
		border: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.border)),
		composerEdge: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.composerBorder)),
		diffAdd: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Background(lipgloss.Color(colors.diffAddSurface)),
		diffRemove: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Background(lipgloss.Color(colors.diffRemoveSurface)),
		diffContext: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.muted)).
			Background(lipgloss.Color(colors.diffContextSurface)),
		diffLineNumber: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.faint)),
		help: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(colors.border)).
			Padding(0, 1),
	}
}

// markdownStyle 生成与当前色板一致的 Glamour Markdown 样式。
func (t theme) markdownStyle() ansi.StyleConfig {
	config := styles.DarkStyleConfig
	if !lipgloss.HasDarkBackground() {
		config = styles.LightStyleConfig
	}
	config.Document.Color = colorPointer(t.colors.text)
	config.Document.Margin = uintPointer(0)
	config.Heading.Color = colorPointer(t.colors.markdownHeading1)
	config.H1.Color = colorPointer(t.colors.markdownHeading1)
	config.H1.Bold = boolPointer(true)
	config.H1.Underline = boolPointer(true)
	config.H1.Prefix = "■ "
	config.H1.Suffix = ""
	config.H1.BackgroundColor = nil
	config.H2.Color = colorPointer(t.colors.markdownHeading2)
	config.H2.Bold = boolPointer(true)
	config.H2.Prefix = "▌ "
	config.H2.Suffix = ""
	config.H3.Color = colorPointer(t.colors.markdownHeading3)
	config.H3.Bold = boolPointer(true)
	config.H3.Prefix = "▎ "
	config.H3.Suffix = ""
	config.H4.Color = colorPointer(t.colors.text)
	config.H4.Bold = boolPointer(true)
	config.H4.Prefix = "▏ "
	config.H4.Suffix = ""
	config.H5.Color = colorPointer(t.colors.muted)
	config.H5.Bold = boolPointer(true)
	config.H5.Prefix = "▏ "
	config.H5.Suffix = ""
	config.H6.Color = colorPointer(t.colors.faint)
	config.H6.Italic = boolPointer(true)
	config.H6.Prefix = "▏ "
	config.H6.Suffix = ""
	config.Link.Color = colorPointer(t.colors.muted)
	config.Link.Underline = boolPointer(true)
	config.LinkText.Color = colorPointer(t.colors.markdownLink)
	config.LinkText.Bold = boolPointer(true)
	config.Code.Color = colorPointer(t.colors.markdownCode)
	config.Code.BackgroundColor = nil
	config.Code.Prefix = " "
	config.Code.Suffix = " "
	config.Code.Bold = nil
	// 正文颜色由 Document 继承。若在 Text 上固定颜色，标题和引用内部的
	// 文本会被再次覆盖成正文色，失去块级强调。
	config.Text.Color = nil
	config.Strong.Color = colorPointer(t.colors.markdownStrong)
	config.Strong.Bold = boolPointer(true)
	config.Emph.Color = colorPointer(t.colors.markdownHeading3)
	config.Emph.Italic = boolPointer(true)
	config.Strikethrough.Color = colorPointer(t.colors.faint)
	config.Strikethrough.CrossedOut = boolPointer(true)
	config.CodeBlock.Theme = "charm"
	config.CodeBlock.BackgroundColor = colorPointer(t.colors.codeSurface)
	config.Table.RowSeparator = stringPointer("─")
	config.Table.ColumnSeparator = stringPointer("│")
	config.Table.CenterSeparator = stringPointer("┼")
	config.BlockQuote.Color = colorPointer(t.colors.markdownQuote)
	config.BlockQuote.IndentToken = stringPointer("▎ ")
	config.Item.Color = colorPointer(t.colors.markdownHeading1)
	config.Item.BlockPrefix = ""
	config.Item.Prefix = "• "
	config.Enumeration.Color = colorPointer(t.colors.markdownHeading1)
	config.Enumeration.BlockPrefix = ""
	config.Enumeration.Prefix = ". "
	config.Image.Color = colorPointer(t.colors.accent)
	config.Image.Underline = boolPointer(true)
	config.ImageText.Color = colorPointer(t.colors.faint)
	config.DefinitionTerm.Color = colorPointer(t.colors.markdownHeading1)
	config.DefinitionTerm.Bold = boolPointer(true)
	config.DefinitionDescription.Color = colorPointer(t.colors.muted)
	config.HorizontalRule.Color = colorPointer(t.colors.border)
	config.HorizontalRule.Format = "\n────────\n"
	return config
}

// colorPointer 返回字符串颜色的地址。
func colorPointer(value string) *string {
	return &value
}

// boolPointer 返回布尔值的地址。
func boolPointer(value bool) *bool {
	return &value
}

// uintPointer 返回无符号整数的地址。
func uintPointer(value uint) *uint {
	return &value
}

// stringPointer 返回字符串的地址。
func stringPointer(value string) *string {
	return &value
}

// trimRendered 清理 Glamour 输出的首尾空行和每行尾随空白。
func trimRendered(value string) string {
	value = strings.TrimLeft(value, "\n")
	lines := strings.Split(value, "\n")
	for index := range lines {
		lines[index] = trimStyledRight(lines[index])
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\r\n")
}

// trimStyledRight 去除行尾空白，同时保留空白之后的 ANSI 结束序列。
func trimStyledRight(value string) string {
	suffix := ""
	for {
		location := trailingANSIPattern.FindStringIndex(value)
		if location != nil {
			suffix = value[location[0]:] + suffix
			value = value[:location[0]]
			continue
		}

		trimmed := strings.TrimRight(value, " \t")
		if trimmed == value {
			break
		}
		value = trimmed
	}
	return value + suffix
}
