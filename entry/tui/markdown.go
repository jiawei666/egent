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
	//
	// 首尾空行不留：块与块之间的间隔由拼接方决定（整段渲染按空行、流式分段
	// 按定稿边界），留着会让分段拼出来的结果比整段渲染多出空行。
	return strings.Trim(wrapPlain(strings.Join(parts, "\n\n"), r.width), "\n")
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
	fenceStart := 0
	fenceLang := ""
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		trimmed := strings.TrimSpace(line)
		if fence := markdownFence(trimmed); fence != "" {
			if delimiter == "" {
				delimiter = fence
				fenceStart = index
				fenceLang = strings.TrimSpace(trimmed[len(fence):])
				continue
			}
			if fence == delimiter {
				if rendered, ok := r.renderMermaidChunk(
					fenceLang, lines[fenceStart+1:index],
				); ok {
					flush()
					chunks = append(chunks, markdownChunk{lines: rendered})
				} else {
					pending = append(pending, lines[fenceStart:index+1]...)
				}
				delimiter = ""
				continue
			}
		}
		if delimiter != "" {
			continue
		}
		if !isMarkdownTableStart(lines, index) {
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
	if delimiter != "" {
		// 围栏没闭合：剩下的行仍按代码块交给 Glamour。
		pending = append(pending, lines[fenceStart:]...)
	}
	flush()
	return chunks
}

// renderMermaidChunk 把 ```mermaid 代码块画成终端流程图。
//
// 只画 flowchart/graph，且只在不认识的图表类型面前放手：解析不出来时返回
// false，由调用方保留原始代码块，不能把看不懂的图直接弄丢。
func (r *markdownRenderer) renderMermaidChunk(lang string, body []string) ([]string, bool) {
	if !mermaidInfo(lang) {
		return nil, false
	}
	return renderMermaidDiagram(body, r.width, r.theme)
}

// mermaidInfo 判断代码块语言标记是不是 mermaid。
//
// 围栏语言后面可能带标题等选项（```mermaid title="x"），只看第一个词。
func mermaidInfo(lang string) bool {
	fields := strings.Fields(lang)
	if len(fields) == 0 {
		return false
	}
	return strings.EqualFold(fields[0], "mermaid")
}

// splitStreamingMarkdown 把流式正文切成已定稿的段落前缀和还在增长的尾巴。
//
// 切点取最后一个不在代码围栏里的空行之后：空行结束一个段落，后面的增量不会
// 改写它。整段重排的代价随已输出量线性增长，流式期间每批都按全文重算一遍，
// 输出越多越卡。
func splitStreamingMarkdown(text string) (string, string) {
	cut := 0
	fence := ""
	for start := 0; start < len(text); {
		lineEnd := len(text)
		if offset := strings.IndexByte(text[start:], '\n'); offset >= 0 {
			lineEnd = start + offset + 1
		}
		trimmed := strings.TrimSpace(text[start:lineEnd])
		if marker := markdownFence(trimmed); marker != "" {
			switch {
			case fence == "":
				fence = marker
			case fence == marker:
				fence = ""
			}
		} else if fence == "" && trimmed == "" {
			cut = lineEnd
		}
		start = lineEnd
	}
	return text[:cut], text[cut:]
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
