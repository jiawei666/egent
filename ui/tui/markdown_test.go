package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// sgrPattern 匹配终端样式控制序列。
var sgrPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// lastSGRBefore 返回指定文本之前最后一个终端样式序列。
func lastSGRBefore(value string, token string) string {
	index := strings.Index(value, token)
	if index < 0 {
		return ""
	}
	matches := sgrPattern.FindAllString(value[:index], -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

// TestMarkdownHighlightRendersCommonFormats 验证常见 Markdown 元素具有
// 独立于正文的终端样式，尤其确认行内代码只有前景色而没有底色块。
func TestMarkdownHighlightRendersCommonFormats(t *testing.T) {
	source := strings.Join([]string{
		"# 一级标题",
		"",
		"## 二级标题",
		"",
		"### 三级标题",
		"",
		"#### 四级标题",
		"",
		"##### 五级标题",
		"",
		"###### 六级标题",
		"",
		"正文 **粗体**，*斜体*，~~删除~~，`edit`，[链接](https://example.com)。",
		"",
		"- 无序列表",
		"  - 嵌套列表",
		"- [x] 已完成任务",
		"- [ ] 待办任务",
		"",
		"1. 有序列表",
		"",
		"> 引用内容",
		"",
		"---",
		"",
		"| 名称 | 说明 |",
		"| --- | --- |",
		"| `edit` | 修改 |",
		"",
		"```go",
		`func main() { fmt.Println("hello") }`,
		"```",
	}, "\n")

	rendered := newMarkdownRenderer(80, newTheme()).render(source)
	plain := ansi.Strip(rendered)
	for _, expected := range []string{
		"一级标题",
		"六级标题",
		"正文",
		"粗体",
		"斜体",
		"删除",
		"edit",
		"链接",
		"无序列表",
		"嵌套列表",
		"已完成任务",
		"待办任务",
		"有序列表",
		"引用内容",
		"func main()",
	} {
		if !strings.Contains(plain, expected) {
			t.Fatalf("rendered transcript does not contain %q:\n%s", expected, plain)
		}
	}
	for _, marker := range []string{"# 一级标题", "**粗体**", "~~删除~~", "`edit`"} {
		if strings.Contains(plain, marker) {
			t.Fatalf("rendered transcript exposes raw Markdown marker %q", marker)
		}
	}

	bodyStyle := lastSGRBefore(rendered, "正文")
	if bodyStyle == "" {
		t.Fatal("body text does not have an ANSI style")
	}

	headingStyles := []string{
		lastSGRBefore(rendered, "一级标题"),
		lastSGRBefore(rendered, "二级标题"),
		lastSGRBefore(rendered, "三级标题"),
		lastSGRBefore(rendered, "四级标题"),
		lastSGRBefore(rendered, "五级标题"),
		lastSGRBefore(rendered, "六级标题"),
	}
	for index, style := range headingStyles {
		if style == "" || style == bodyStyle {
			t.Fatalf("heading %d style = %q, body style = %q", index+1, style, bodyStyle)
		}
	}
	if first := headingStyles[0]; !strings.Contains(first, ";1") || !strings.Contains(first, ";4") {
		t.Fatalf("H1 style = %q, want bold and underlined", first)
	}

	inlineCodeStyle := lastSGRBefore(rendered, " edit ")
	if inlineCodeStyle == "" || inlineCodeStyle == bodyStyle {
		t.Fatalf("inline code style = %q, body style = %q", inlineCodeStyle, bodyStyle)
	}
	if !strings.Contains(inlineCodeStyle, "38;") {
		t.Fatalf("inline code style = %q, want foreground color", inlineCodeStyle)
	}
	if strings.Contains(inlineCodeStyle, "48;") {
		t.Fatalf("inline code style = %q, want no background block", inlineCodeStyle)
	}
	if strings.Contains(inlineCodeStyle, ";1m") {
		t.Fatalf("inline code style = %q, want non-bold text", inlineCodeStyle)
	}

	styleCases := []struct {
		name  string
		token string
		want  string
	}{
		{name: "bold", token: "粗体", want: ";1m"},
		{name: "emphasis", token: "斜体", want: ";3m"},
		{name: "strikethrough", token: "删除", want: ";9m"},
		{name: "bullet", token: "• ", want: "38;"},
		{name: "quote", token: "引用内容", want: "38;"},
		{name: "code block", token: "func", want: "38;5;"},
	}
	for _, testCase := range styleCases {
		style := lastSGRBefore(rendered, testCase.token)
		if style == "" || style == bodyStyle {
			t.Fatalf("%s style = %q, body style = %q", testCase.name, style, bodyStyle)
		}
		if !strings.Contains(style, testCase.want) {
			t.Fatalf("%s style = %q, want %q", testCase.name, style, testCase.want)
		}
	}
}

// TestFinalAnswerKeepsInlineCodeHighlightWithoutFrame 验证最终回复不添加
// 标题和左侧强调线，同时保留正文中的行内代码前景色。
func TestFinalAnswerKeepsInlineCodeHighlightWithoutFrame(t *testing.T) {
	current := testModel(t)
	turnID := "turn-inline-style"
	message := domain.Message{
		Role:    domain.RoleAssistant,
		StepSeq: 1,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "已经用 `edit` 完成修改。"},
		},
	}
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type: domain.EventModelCompleted,
			Message: &domain.Message{
				Role:    domain.RoleAssistant,
				StepSeq: 1,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: "已经用 `edit` 完成修改。"},
				},
			},
		},
	))
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type:   domain.EventTurnCompleted,
			Result: &domain.TurnResult{Message: message},
		},
	))

	rendered := current.transcriptView()
	inlineCodeStyle := lastSGRBefore(rendered, " edit ")
	if !strings.Contains(inlineCodeStyle, "38;") {
		t.Fatalf("final inline code style = %q, want foreground color", inlineCodeStyle)
	}
	if strings.Contains(inlineCodeStyle, "48;") {
		t.Fatalf("final inline code style = %q, want no background block", inlineCodeStyle)
	}
	plain := ansi.Strip(rendered)
	if strings.Contains(plain, "◆ egent") {
		t.Fatalf("final answer still contains the removed title:\n%s", plain)
	}
	// 欢迎页的快捷键方框同样使用竖线边框，这里只检查助手回复本身。
	var answer *block
	for index := range current.blocks {
		if current.blocks[index].kind == blockAssistant {
			answer = current.blocks[index]
		}
	}
	if answer == nil {
		t.Fatalf("transcript has no assistant block:\n%s", plain)
	}
	answerText := ansi.Strip(current.renderBlock(answer, current.contentWidth()))
	for _, line := range strings.Split(answerText, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "│") {
			t.Fatalf("final answer still contains the removed left rail:\n%s", plain)
		}
	}
}

// TestMarkdownWrapsWithinWidth 验证窄终端下中文长句和超长代码行会按显示
// 宽度折行。
//
// Glamour 的 word wrap 只在空格处断词，中文长句没有可断点，会整行超宽，
// 再被 viewport 从右侧裁掉，看起来像正文丢了半句。
func TestMarkdownWrapsWithinWidth(t *testing.T) {
	source := "所以走自动压缩时，**一条都丢不掉**——但自动压缩压根不会触发，" +
		"因为它要求上下文先超过预算。\n\n" +
		"```go\n" +
		"for droppedGroups < len(groups)-1 && stats.EstimatedInputTokens > budget.InputLimit {\n" +
		"}\n" +
		"```\n"

	for _, width := range []int{40, 60, 80, 96, 120, 160} {
		renderer := newMarkdownRenderer(width, testModel(t).theme)
		rendered := renderer.render(source)
		for _, line := range strings.Split(rendered, "\n") {
			if got := ansi.StringWidth(line); got > renderer.width {
				t.Errorf(
					"width=%d: 行宽 %d 超过 %d：%q",
					width,
					got,
					renderer.width,
					ansi.Strip(line),
				)
			}
		}
	}
}
