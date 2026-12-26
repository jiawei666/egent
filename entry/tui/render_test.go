package tui

import (
	"context"
	"reflect"
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
)

// renderTestModel 创建一个已就绪的界面模型，尺寸取宽终端常见值。
func renderTestModel() *model {
	m := newModel(context.Background(), nil, Options{
		ModelName:     "test-model",
		ContextWindow: 100000,
	})
	m.width = 140
	m.height = 40
	m.ready = true
	m.relayout()
	m.refreshViewport()
	return m
}

// Test长文本渲染与输入框折行 锁住三处会随内容长度一起放大、在长输出和长
// 草稿上表现为界面卡死的重绘成本，以及输入框折行本身的显示规则。
func Test长文本渲染与输入框折行(t *testing.T) {
	t.Run("markdown 行尾不带补位空白", func(t *testing.T) {
		m := renderTestModel()
		// 每行都明显短于正文宽度：任何补位空白都会直接落在行尾。
		source := strings.Repeat("普通段落文字 with **粗体** and `code`。\n\n", 40) +
			"- 列表一\n- 列表二\n\n> 引用一段话\n\n```go\nfunc main() {}\n```\n"

		rendered := m.markdown.render(source)
		for _, line := range strings.Split(rendered, "\n") {
			plain := xansi.Strip(line)
			if plain != strings.TrimRight(plain, " \t") {
				t.Fatalf("markdown 行尾仍带空白：%q", plain)
			}
			if width := xansi.StringWidth(line); width > m.contentWidth() {
				t.Fatalf("markdown 行宽 %d 超过正文宽度 %d：%q", width, m.contentWidth(), plain)
			}
		}
		// Glamour 的补位空白是一个空格一对前景色序列，宽终端上一行就十几 KB。
		// 去掉之后渲染体积应和源文本同量级，而不是放大一个数量级。
		if len(rendered) > 8*len(source) {
			t.Fatalf("渲染体积 %d 远超源文本 %d", len(rendered), len(source))
		}
	})

	t.Run("流式分段渲染与整段一致", func(t *testing.T) {
		m := renderTestModel()
		source := "# 标题\n\n第一段文字，带 **粗体** 和 `代码`。\n\n" +
			"- 列表一\n- 列表二\n\n> 引用一段话\n\n" +
			"```go\nfunc main() {\n\tprintln(1)\n}\n```\n\n结束段。\n"
		current := m.appendTextBlock("assistant:t1:0", blockAssistant, "t1", 0, "")
		// 逐字入库：每来一批增量都会走一次流式渲染。
		for _, letter := range source {
			current.text += string(letter)
			current.revision++
			m.relayout()
		}
		streamed := strings.TrimSuffix(xansi.Strip(current.cached), "▍")
		// 已定稿的段落前缀渲染一次就缓存住，否则每批增量都按整段全文重排。
		prefix, _ := splitStreamingMarkdown(source)
		if current.markdownPrefix != prefix {
			t.Fatalf(
				"流式前缀 = %q，期望停在最后一个段落边界 %q",
				current.markdownPrefix,
				prefix,
			)
		}
		if current.markdownPrefixRendered != m.markdown.render(prefix) {
			t.Errorf("流式前缀缓存 = %q，与整段渲染前缀不一致", current.markdownPrefixRendered)
		}

		current.streaming = false
		current.revision++
		m.relayout()
		if whole := xansi.Strip(current.cached); streamed != whole {
			t.Errorf(
				"流式拼接与整段渲染不一致：\n流式：\n%s\n整段：\n%s",
				streamed,
				whole,
			)
		}
	})

	t.Run("流式切点停在代码围栏之外的段落边界", func(t *testing.T) {
		prefix, tail := splitStreamingMarkdown(
			"第一段\n\n```go\n\n未闭合的代码块\n\n第二段\n",
		)
		if prefix != "第一段\n\n" {
			t.Errorf("前缀 = %q，期望停在围栏前的空行", prefix)
		}
		if !strings.Contains(tail, "未闭合的代码块") ||
			!strings.Contains(tail, "第二段") {
			t.Errorf("尾巴 = %q，期望包含围栏内的空行之后的全部内容", tail)
		}

		prefix, tail = splitStreamingMarkdown("还没有空行的一段正文")
		if prefix != "" || tail != "还没有空行的一段正文" {
			t.Errorf("无空行时应整段留在尾巴：prefix=%q tail=%q", prefix, tail)
		}
	})

	t.Run("输入框只折行一次并只渲染可见行", func(t *testing.T) {
		m := renderTestModel()
		m.composer.Focus()
		m.composer.InsertString(strings.Repeat(
			"这是一段粘贴进来的长文字 with english ",
			4000,
		))
		m.relayout()

		rows := m.composerBodyLines()
		if len(rows) != maxComposerLines {
			t.Fatalf("可见行数 = %d，期望 %d", len(rows), maxComposerLines)
		}
		// 草稿没变时复用上一次的折行结果：每帧重折一遍整段草稿是粘贴长文本后
		// 卡顿的来源。
		value := m.composer.Value()
		first := m.composerVisualLines(value, m.composer.Width())
		second := m.composerVisualLines(value, m.composer.Width())
		if &first[0][0] != &second[0][0] {
			t.Error("草稿未变仍重新折行")
		}
		// 宽度变化必须重新折行，否则换窗口大小后行数和光标位置会错位。
		m.width = 90
		m.relayout()
		if narrowed := m.composerBodyLines(); len(narrowed) != maxComposerLines {
			t.Errorf("换宽度后可见行数 = %d，期望 %d", len(narrowed), maxComposerLines)
		}
		if &m.composerWrap.rows[0][0] == &first[0][0] {
			t.Error("宽度变化后仍然复用旧宽度的折行结果")
		}
		// 可见窗口之外的行不生成样式：窗口只有十行，分配次数不该随草稿行数增长。
		if allocs := testing.AllocsPerRun(5, func() {
			m.composerBodyLines()
		}); allocs > 400 {
			t.Errorf("一帧输入框渲染分配了 %.0f 次，屏幕外的行也在渲染", allocs)
		}
	})

	t.Run("折行宽度与可见窗口", func(t *testing.T) {
		m := renderTestModel()
		m.composer.Focus()

		draft := strings.Join([]string{
			"第一行",
			strings.Repeat("很长的第二行文字", 20),
			"最后一行",
		}, "\n")
		m.composer.InsertString(draft)
		m.relayout()

		visual := m.composerVisualLines(draft, m.composer.Width())
		if len(visual) != 3 {
			t.Fatalf("逻辑行数 = %d，期望 3", len(visual))
		}
		if len(visual[1]) < 2 {
			t.Errorf("超长逻辑行没有折行：%d 行", len(visual[1]))
		}
		for _, row := range visual[1][:len(visual[1])-1] {
			if width := xansi.StringWidth(row); width != m.composer.Width() {
				t.Errorf("软换行行宽 = %d，期望 %d", width, m.composer.Width())
			}
		}

		// 光标在末尾时窗口显示最后一行，不是前几行。
		rows := m.composerBodyLines()
		last := xansi.Strip(rows[len(rows)-1])
		if !strings.Contains(last, "最后一行") {
			t.Errorf("末行 = %q，期望显示光标所在的最后一行", last)
		}
		if !reflect.DeepEqual(rows, m.composerBodyLines()) {
			t.Error("同一帧重复渲染输入框结果不稳定")
		}
	})
}
