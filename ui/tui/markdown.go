package tui

import (
	"strings"

	"github.com/charmbracelet/glamour"
)

// markdownRenderer 按当前终端宽度渲染 Markdown。
type markdownRenderer struct {
	// width 是本次渲染器使用的内容宽度。
	width int
	// theme 是当前表格边框使用的界面主题。
	theme theme
	// renderer 是 Glamour 终端渲染器。
	renderer *glamour.TermRenderer
}

// newMarkdownRenderer 创建指定宽度的 Markdown 渲染器。
func newMarkdownRenderer(width int, theme theme) *markdownRenderer {
	if width < 24 {
		width = 24
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(theme.markdownStyle()),
		glamour.WithWordWrap(width),
		glamour.WithPreservedNewLines(),
	)
	if err != nil {
		return &markdownRenderer{width: width, theme: theme}
	}
	return &markdownRenderer{width: width, theme: theme, renderer: renderer}
}

// render 把 Markdown 转换为终端文本；失败时退回原始 Markdown。
//
// Glamour 的表格只按空格折行，单元格里的长单词不会断开，窄终端上整行
// 会被顶宽、列分隔线与表头错位。这里先把放不下的表格拎出来单独重排，
// 其余内容照旧交给 Glamour。
func (r *markdownRenderer) render(source string) string {
	if r == nil || r.renderer == nil {
		return strings.TrimSpace(source)
	}
	parts := make([]string, 0, 2)
	for _, chunk := range r.splitMarkdownChunks(source) {
		if len(chunk.lines) > 0 {
			parts = append(parts, strings.Join(chunk.lines, "\n"))
			continue
		}
		if strings.TrimSpace(chunk.text) == "" {
			continue
		}
		rendered, err := r.renderer.Render(chunk.text)
		if err != nil {
			parts = append(parts, strings.TrimSpace(chunk.text))
			continue
		}
		parts = append(parts, decorateMarkdownTables(trimRendered(rendered), r.theme))
	}
	// Glamour 的 word wrap 只在空格处断词，中文长句和超长代码行没有断点，
	// 会整行超宽再被 viewport 裁掉。复用正文同一套按显示宽度折行的实现兜底。
	return wrapPlain(strings.Join(parts, "\n\n"), r.width)
}

// markdownChunk 是渲染器要分别处理的源片段。
type markdownChunk struct {
	// text 是交给 Glamour 渲染的 Markdown 文本。
	text string
	// lines 是已经按窄宽度重排好的表格行。
	lines []string
}

// splitMarkdownChunks 把源文本切成普通文本和需要重排的表格。
func (r *markdownRenderer) splitMarkdownChunks(source string) []markdownChunk {
	lines := strings.Split(source, "\n")
	chunks := make([]markdownChunk, 0, 2)
	pending := make([]string, 0, len(lines))
	flush := func() {
		if len(pending) == 0 {
			return
		}
		chunks = append(chunks, markdownChunk{text: strings.Join(pending, "\n")})
		pending = make([]string, 0, 8)
	}

	delimiter := ""
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		trimmed := strings.TrimSpace(line)
		if fence := markdownFence(trimmed); fence != "" {
			switch delimiter {
			case "":
				delimiter = fence
			case fence:
				delimiter = ""
			}
			pending = append(pending, line)
			continue
		}
		if delimiter != "" || !isMarkdownTableStart(lines, index) {
			pending = append(pending, line)
			continue
		}

		end := index + 2
		for end < len(lines) && strings.Contains(lines[end], "|") &&
			strings.TrimSpace(lines[end]) != "" {
			end++
		}
		block, ok := parseMarkdownTableBlock(lines[index:end])
		if !ok {
			pending = append(pending, line)
			continue
		}
		if markdownTablePlainWidth(block) <= r.width {
			pending = append(pending, lines[index:end]...)
			index = end - 1
			continue
		}
		flush()
		chunks = append(chunks, markdownChunk{
			lines: renderNarrowMarkdownTable(block, r.width, r.theme),
		})
		index = end - 1
	}
	flush()
	return chunks
}

// markdownFence 返回代码块围栏标记，非围栏行返回空字符串。
func markdownFence(trimmed string) string {
	for _, fence := range []string{"```", "~~~"} {
		if strings.HasPrefix(trimmed, fence) {
			return fence
		}
	}
	return ""
}
