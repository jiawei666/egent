// Package tui 提供基于 Bubble Tea 的终端交互界面。
package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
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

const (
	// Markdown 语法色采用 Dracula 官方深色色板与 Alucard 官方浅色色板，
	// 色值来源：https://draculatheme.com/spec。
	// draculaPink 是 Dracula 深色色板的粉色。
	draculaPink = "#FF79C6"
	// draculaPurple 是 Dracula 深色色板的紫色。
	draculaPurple = "#BD93F9"
	// draculaCyan 是 Dracula 深色色板的青色。
	draculaCyan = "#8BE9FD"
	// draculaGreen 是 Dracula 深色色板的绿色。
	draculaGreen = "#50FA7B"
	// draculaOrange 是 Dracula 深色色板的橙色。
	draculaOrange = "#FFB86C"
	// draculaYellow 是 Dracula 深色色板的黄色。
	draculaYellow = "#F1FA8C"
	// alucardPink 是 Alucard 浅色色板的粉色。
	alucardPink = "#A3144D"
	// alucardPurple 是 Alucard 浅色色板的紫色。
	alucardPurple = "#644AC9"
	// alucardCyan 是 Alucard 浅色色板的青色。
	alucardCyan = "#036A96"
	// alucardGreen 是 Alucard 浅色色板的绿色。
	alucardGreen = "#14710A"
	// alucardOrange 是 Alucard 浅色色板的橙色。
	alucardOrange = "#A34D14"
	// alucardYellow 是 Alucard 浅色色板的黄色。
	alucardYellow = "#846E15"
)

const (
	// surfaceAlphaSoft 是用户输入块等大面积底色的不透明度。
	//
	// 终端单元格没有 alpha 通道，把强调色按较低不透明度混进终端背景后，
	// 底色会像一层薄雾而不是一整块实色。
	surfaceAlphaSoft = 0.10
	// surfaceAlphaSoftLight 是浅色终端上大面积底色的不透明度。
	//
	// 浅色背景上叠深色提升的对比度更高，所以取更小的值。
	surfaceAlphaSoftLight = 0.05
	// surfaceAlphaCode 是行内代码和代码块底色的不透明度。
	surfaceAlphaCode = 0.06
	// surfaceAlphaTint 是菜单选中行底色的不透明度。
	surfaceAlphaTint = 0.16
	// diffAddSurfaceDark 是深色终端的新增行底色，取 GitHub diff 配色。
	diffAddSurfaceDark = "#213A2B"
	// diffRemoveSurfaceDark 是深色终端的删除行底色。
	diffRemoveSurfaceDark = "#4A221D"
	// diffAddSurfaceLight 是浅色终端的新增行底色，取 GitHub diff 配色。
	diffAddSurfaceLight = "#DAFBE1"
	// diffRemoveSurfaceLight 是浅色终端的删除行底色。
	diffRemoveSurfaceLight = "#FFEBE9"
	// surfaceTintLight 是深色终端上叠加的浅色薄层颜色。
	surfaceTintLight = "#FFFFFF"
	// surfaceTintDark 是浅色终端上叠加的深色薄层颜色。
	surfaceTintDark = "#000000"
	// fallbackDarkBackground 是无法读取终端背景时假设的深色背景。
	fallbackDarkBackground = "#1E1E24"
	// fallbackLightBackground 是无法读取终端背景时假设的浅色背景。
	fallbackLightBackground = "#FCFCFD"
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
	// userBlockForeground 是用户输入块的前景色，沿用正文色。
	userBlockForeground string
	// userBlockBackground 是用户输入块的半透明底色，由浅色薄层混入终端背景得到。
	userBlockBackground string
	// composerBorder 是输入框卡片边框颜色。
	composerBorder string
	// diffAddSurface 是新增行的底色。
	diffAddSurface string
	// diffRemoveSurface 是删除行的底色。
	diffRemoveSurface string
	// selectionSurface 是菜单选中行的半透明底色。
	selectionSurface string
	// codeSurface 是行内代码和代码块的半透明背景色。
	codeSurface string
	// markdownHeading1 是 Markdown 一级标题颜色。
	markdownHeading1 string
	// markdownHeading2 是 Markdown 二级标题颜色。
	markdownHeading2 string
	// markdownHeading3 是 Markdown 三级标题颜色。
	markdownHeading3 string
	// markdownStrong 是 Markdown 粗体颜色。
	markdownStrong string
	// markdownCode 是 Markdown 行内代码颜色。
	markdownCode string
	// markdownLink 是 Markdown 链接文字颜色。
	markdownLink string
	// markdownQuote 是 Markdown 引用颜色。
	markdownQuote string
}

// currentPalette 根据终端背景选择深色或浅色语义色。
func currentPalette() palette {
	background := terminalBackground()
	if lipgloss.HasDarkBackground() {
		return palette{
			primary:             colorCharple,
			secondary:           colorDolly,
			accent:              colorBok,
			text:                "#ECEBF0",
			muted:               "#BFBCC8",
			faint:               "#8D8996",
			success:             colorJulep,
			error:               colorSriracha,
			warning:             colorMustard,
			border:              "#3A3943",
			userBlockForeground: "#ECEBF0",
			userBlockBackground: blendHex(background, surfaceTintLight, surfaceAlphaSoft),
			composerBorder:      "#4A4658",
			diffAddSurface:      diffAddSurfaceDark,
			diffRemoveSurface:   diffRemoveSurfaceDark,
			selectionSurface:    blendHex(background, colorCharple, surfaceAlphaTint),
			codeSurface:         blendHex(background, surfaceTintLight, surfaceAlphaCode),
			markdownHeading1:    draculaPink,
			markdownHeading2:    draculaPurple,
			markdownHeading3:    draculaCyan,
			markdownStrong:      draculaOrange,
			markdownCode:        draculaGreen,
			markdownLink:        draculaCyan,
			markdownQuote:       draculaYellow,
		}
	}
	return palette{
		primary:             "#5438E8",
		secondary:           "#C026C4",
		accent:              "#007A69",
		text:                "#24232B",
		muted:               "#676471",
		faint:               "#8B8794",
		success:             "#007A4D",
		error:               "#B52342",
		warning:             "#8A6500",
		border:              "#D5D2DC",
		userBlockForeground: "#24232B",
		userBlockBackground: blendHex(background, surfaceTintDark, surfaceAlphaSoftLight),
		composerBorder:      "#D6D1DF",
		diffAddSurface:      diffAddSurfaceLight,
		diffRemoveSurface:   diffRemoveSurfaceLight,
		selectionSurface:    blendHex(background, "#5438E8", surfaceAlphaTint),
		codeSurface:         blendHex(background, surfaceTintDark, surfaceAlphaCode),
		markdownHeading1:    alucardPink,
		markdownHeading2:    alucardPurple,
		markdownHeading3:    alucardCyan,
		markdownStrong:      alucardOrange,
		markdownCode:        alucardGreen,
		markdownLink:        alucardCyan,
		markdownQuote:       alucardYellow,
	}
}

// terminalBackgroundColor 缓存在启动时探测到的终端背景色，探测失败时为空。
var terminalBackgroundColor = sync.OnceValue(detectTerminalBackground)

// terminalBackground 返回计算薄层底色时使用的终端背景色。
func terminalBackground() string {
	if detected := terminalBackgroundColor(); detected != "" {
		return detected
	}
	if lipgloss.HasDarkBackground() {
		return fallbackDarkBackground
	}
	return fallbackLightBackground
}

// detectTerminalBackground 读取终端背景色，无法确定时返回空字符串。
//
// 只有终端返回 24 位颜色时才采用实测值；其它情况（非交互终端、tmux 透传
// 缺失、终端不支持 OSC 11）交给调用方退回固定假设值。
func detectTerminalBackground() string {
	output := lipgloss.DefaultRenderer().Output()
	if output == nil {
		return ""
	}
	rgb, ok := output.BackgroundColor().(termenv.RGBColor)
	if !ok {
		return ""
	}
	red, green, blue, parsed := parseHexColor(string(rgb))
	if !parsed {
		return ""
	}
	return fmt.Sprintf("#%02X%02X%02X", red, green, blue)
}

// pulse 返回运行状态圆点在第 level 级亮度上的样式。
//
// 颜色从更弱的辅助色混向成功色，形成由暗到亮的脉冲；level 超界时收敛到
// 两端，避免调用方额外夹取。
func (t theme) pulse(level int, levels int) lipgloss.Style {
	alpha := 1.0
	if levels > 1 {
		alpha = float64(max(0, min(level, levels-1))) / float64(levels-1)
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(
		blendHex(t.colors.faint, t.colors.success, alpha),
	))
}

// runDotLevels 返回当前色彩档位下运行中状态点使用的档数。
//
// 真彩走连续渐变，256 色退到 8 档，16 色只有 4 档，无色终端不参与动画。
func runDotLevels() int {
	switch lipgloss.ColorProfile() {
	case termenv.TrueColor:
		return 24
	case termenv.ANSI256:
		return 8
	case termenv.ANSI:
		return 4
	default:
		return 1
	}
}

// runDot 返回运行中状态点在指定档位上的样式。
//
// 亮度按余弦在同一色系里往返，档数由终端色彩能力决定，避免量化成硬跳。
func (t theme) runDot(step int, levels int) lipgloss.Style {
	const (
		// runDotBright 是呼吸最亮时的权重。
		runDotBright = 1.0
		// runDotDim 是呼吸最暗时的权重。
		runDotDim = 0.34
	)
	if levels <= 1 {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(t.colors.primary))
	}
	index := ((step % levels) + levels) % levels
	breath := 0.5 + 0.5*math.Cos(2*math.Pi*float64(index)/float64(levels))
	weight := runDotDim + (runDotBright-runDotDim)*breath
	// 呼吸走主题紫这一支色系，只调亮度不换色相。
	return lipgloss.NewStyle().Foreground(lipgloss.Color(blendHex(
		terminalBackground(), t.colors.primary, weight,
	)))
}

// blendHex 按不透明度把 tint 叠到 base 上，返回十六进制颜色。
func blendHex(base string, tint string, alpha float64) string {
	baseRed, baseGreen, baseBlue, ok := parseHexColor(base)
	if !ok {
		return tint
	}
	tintRed, tintGreen, tintBlue, ok := parseHexColor(tint)
	if !ok {
		return base
	}
	alpha = math.Max(0, math.Min(1, alpha))
	blend := func(baseChannel int, tintChannel int) int {
		mixed := float64(baseChannel)*(1-alpha) + float64(tintChannel)*alpha
		return int(math.Round(mixed))
	}
	return fmt.Sprintf(
		"#%02X%02X%02X",
		blend(baseRed, tintRed),
		blend(baseGreen, tintGreen),
		blend(baseBlue, tintBlue),
	)
}

// parseHexColor 把 #RRGGBB 解析为三个通道值。
func parseHexColor(value string) (int, int, int, bool) {
	encoded, err := strconv.ParseUint(strings.TrimPrefix(value, "#"), 16, 24)
	if err != nil {
		return 0, 0, 0, false
	}
	return int(encoded >> 16), int(encoded>>8) & 0xff, int(encoded) & 0xff, true
}

// theme 保存界面各区域的 Lip Gloss 样式。
type theme struct {
	// colors 是当前语义色板。
	colors palette
	// title 是品牌标题样式。
	title lipgloss.Style
	// prompt 是用户输入提示符样式。
	prompt lipgloss.Style
	// userBlock 是用户输入块的半透明底色样式。
	userBlock lipgloss.Style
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
	// running 是运行中状态标记样式，使用主题强调色。
	running lipgloss.Style
	// directoryInput 是新建会话时目录输入的样式：强调色加下划线，
	// 和普通草稿区分开。
	directoryInput lipgloss.Style
	// error 是错误状态样式。
	error lipgloss.Style
	// warning 是警告状态样式。
	warning lipgloss.Style
	// tool 是工具标题样式。
	tool lipgloss.Style
	// toolMeta 是工具耗时和统计样式。
	toolMeta lipgloss.Style
	// statAdd 是 +N 改动统计的弱化样式。
	statAdd lipgloss.Style
	// statRemove 是 −N 改动统计的弱化样式。
	statRemove lipgloss.Style
	// border 是分割线样式。
	border lipgloss.Style
	// composerEdge 是输入框卡片边框样式。
	composerEdge lipgloss.Style
	// diffAdd 是新增行样式。
	diffAdd lipgloss.Style
	// diffRemove 是删除行样式。
	diffRemove lipgloss.Style
	// pendingLabel 是待插入输入的 [steer] 标识样式。
	pendingLabel lipgloss.Style
	// pendingText 是待插入输入正文的样式。
	pendingText lipgloss.Style
	// pendingFailedLabel 是未插入输入的 [steer] 标识样式。
	pendingFailedLabel lipgloss.Style
	// pendingFailedText 是未插入输入正文的样式。
	pendingFailedText lipgloss.Style
	// diffContext 是 diff 上下文行样式；不铺底色，直接透出终端背景。
	diffContext lipgloss.Style
	// diffLineNumber 是 diff 行号样式。
	diffLineNumber lipgloss.Style
	// tableHeader 是 Markdown 表格表头样式。
	tableHeader lipgloss.Style
	// help 是帮助面板样式。
	help lipgloss.Style
	// menuSelected 是斜杠菜单整行选中项样式。
	menuSelected lipgloss.Style
	// menuSelectedMarker 是选中项前的强调指示符样式。
	menuSelectedMarker lipgloss.Style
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
		userBlock: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.userBlockForeground)).
			Background(lipgloss.Color(colors.userBlockBackground)),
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
		running: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.accent)),
		directoryInput: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.accent)).
			Underline(true),
		error: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.error)),
		warning: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.warning)),
		tool: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Bold(true),
		toolMeta: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.muted)),
		statAdd: lipgloss.NewStyle().
			Foreground(lipgloss.Color(blendHex(colors.success, colors.text, 0.30))),
		statRemove: lipgloss.NewStyle().
			Foreground(lipgloss.Color(blendHex(colors.error, colors.text, 0.20))),
		border: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.border)),
		composerEdge: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.composerBorder)),
		pendingLabel: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.primary)).
			Bold(true),
		pendingText: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.muted)),
		pendingFailedLabel: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.error)).
			Bold(true),
		pendingFailedText: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.error)),
		diffAdd: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Background(lipgloss.Color(colors.diffAddSurface)),
		diffRemove: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Background(lipgloss.Color(colors.diffRemoveSurface)),
		diffContext: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.muted)),
		diffLineNumber: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.faint)),
		tableHeader: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.markdownHeading2)).
			Bold(true),
		help: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(colors.border)).
			Padding(0, 1),
		menuSelected: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.text)).
			Background(lipgloss.Color(colors.selectionSurface)),
		menuSelectedMarker: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colors.primary)).
			Background(lipgloss.Color(colors.selectionSurface)).
			Bold(true),
	}
}

// markdownStyle 生成与当前色板一致的 Glamour Markdown 样式。
func (t theme) markdownStyle() ansi.StyleConfig {
	dark := lipgloss.HasDarkBackground()
	config := styles.DarkStyleConfig
	if !dark {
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
	// 深色代码块沿用 Dracula 语法高亮，浅色代码块使用高对比度的 GitHub 配置。
	config.CodeBlock.Theme = "github"
	if dark {
		config.CodeBlock.Theme = "dracula"
	}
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
		if start := trailingANSIStart(value); start >= 0 {
			suffix = value[start:] + suffix
			value = value[:start]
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

// trailingANSIStart 返回文本末尾 CSI 或 OSC 序列的起始字节位置。
func trailingANSIStart(value string) int {
	if value == "" {
		return -1
	}

	last := len(value) - 1
	if value[last] == '\x07' {
		if start := strings.LastIndex(value[:last], "\x1b]"); start >= 0 {
			if !strings.ContainsRune(value[start:last], '\x07') {
				return start
			}
		}
	}
	if strings.HasSuffix(value, "\x1b\\") {
		terminator := len(value) - 2
		if start := strings.LastIndex(value[:terminator], "\x1b]"); start >= 0 {
			if !strings.ContainsRune(value[start:terminator], '\x07') {
				return start
			}
		}
	}

	final := value[last]
	if final < 0x40 || final > 0x7e {
		return -1
	}
	start := strings.LastIndexByte(value, '\x1b')
	if start < 0 ||
		start+2 > last ||
		value[start+1] != '[' {
		return -1
	}

	seenIntermediate := false
	for index := start + 2; index < last; index++ {
		current := value[index]
		switch {
		case current >= 0x30 && current <= 0x3f && !seenIntermediate:
		case current >= 0x20 && current <= 0x2f:
			seenIntermediate = true
		default:
			return -1
		}
	}
	return start
}
