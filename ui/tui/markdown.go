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
func (r *markdownRenderer) render(source string) string {
	if r == nil || r.renderer == nil {
		return strings.TrimSpace(source)
	}
	rendered, err := r.renderer.Render(source)
	if err != nil {
		return strings.TrimSpace(source)
	}
	return decorateMarkdownTables(trimRendered(rendered), r.theme)
}
