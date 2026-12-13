package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// mermaidFlowchartSource 是模型给出的典型流程图：三个竖排节点加带标签的边。
const mermaidFlowchartSource = "flowchart LR\n" +
	`    History["Conversation History<br/>原始对话历史<br/>1000 条消息"]` + "\n" +
	`    Context["Model Context<br/>模型可见上下文<br/>摘要 + 最近消息"]` + "\n" +
	`    Request["Model Request<br/>实际模型请求"]` + "\n" +
	"\n" +
	"    History -->|压缩、筛选、裁剪| Context\n" +
	"    Context -->|组合指令、工具定义等| Request\n"

// renderMermaidFence 把 mermaid 源码当代码块交给 Markdown 渲染器。
func renderMermaidFence(t *testing.T, source string, width int) string {
	t.Helper()
	renderer := newMarkdownRenderer(width, newTheme())
	return renderer.render("```mermaid\n" + source + "```\n")
}

// TestRenderMermaidFlowchartChain 确认流程图被画成节点框链，而不是原始代码。
func TestRenderMermaidFlowchartChain(t *testing.T) {
	rendered := renderMermaidFence(t, mermaidFlowchartSource, 76)
	t.Logf("渲染结果：\n%s", rendered)

	for _, want := range []string{
		"Conversation History",
		"原始对话历史",
		"1000 条消息",
		"压缩、筛选、裁剪",
		"Model Context",
		"组合指令、工具定义等",
		"Model Request",
		"▼",
		"┌",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("渲染结果缺少 %q：\n%s", want, rendered)
		}
	}
	for _, unwanted := range []string{"flowchart", "<br/>", "History[", "-->"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("渲染结果仍包含源码 %q：\n%s", unwanted, rendered)
		}
	}
}

// TestRenderMermaidDecisionBranch 确认分叉画成树，且每条边都带自己的标签。
func TestRenderMermaidDecisionBranch(t *testing.T) {
	source := "flowchart TD\n" +
		"    Check{需要工具吗}\n" +
		"    Check -->|是| Call[调用工具]\n" +
		"    Check -->|否| Reply[直接回复]\n"
	rendered := renderMermaidFence(t, source, 76)
	t.Logf("渲染结果：\n%s", rendered)

	for _, want := range []string{"需要工具吗", "├─▶ 是", "└─▶ 否", "调用工具", "直接回复"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("渲染结果缺少 %q：\n%s", want, rendered)
		}
	}
}

// TestRenderMermaidKeepsOtherDiagrams 确认其它图表类型仍按代码块原样展示。
func TestRenderMermaidKeepsOtherDiagrams(t *testing.T) {
	rendered := renderMermaidFence(t, "sequenceDiagram\n    A->>B: 你好\n", 76)
	if !strings.Contains(rendered, "sequenceDiagram") {
		t.Fatalf("时序图被吞掉了：\n%s", rendered)
	}
}

// TestRenderMermaidKeepsFenceWithoutHeader 确认缺 flowchart 头的代码块不被误画。
func TestRenderMermaidKeepsFenceWithoutHeader(t *testing.T) {
	rendered := renderMermaidFence(t, "A --> B\n", 76)
	if !strings.Contains(rendered, "A --> B") {
		t.Fatalf("没有 flowchart 头的代码块被吃掉了：\n%s", rendered)
	}
}

// TestRenderMermaidKeepsCodeBlocks 确认普通代码块不受影响。
func TestRenderMermaidKeepsCodeBlocks(t *testing.T) {
	renderer := newMarkdownRenderer(76, newTheme())
	rendered := ansi.Strip(renderer.render("前文\n\n```go\nfmt.Println(\"hi\")\n```\n"))
	if !strings.Contains(rendered, "fmt.Println") {
		t.Fatalf("普通代码块被吃掉了：\n%s", rendered)
	}
	if !strings.Contains(rendered, "前文") {
		t.Fatalf("代码块前的正文丢了：\n%s", rendered)
	}
}

// TestRenderMermaidLinesFitWidth 确认各种宽度下标签折行后都不超宽。
func TestRenderMermaidLinesFitWidth(t *testing.T) {
	long := "flowchart TD\n" +
		"    A[\"这是一段很长的中文节点描述用来验证折行不会超过终端宽度\"]\n" +
		"    A -->|\"这是一段很长的边标签同样要折行显示\"| B[结束]\n"
	for _, source := range []string{mermaidFlowchartSource, long} {
		for _, width := range []int{40, 60, 76} {
			// 直接看排版结果：经过 Markdown 渲染器后的硬折行会掩盖超宽。
			lines, ok := renderMermaidDiagram(strings.Split(source, "\n"), width, newTheme())
			if !ok {
				t.Fatalf("宽度 %d 下没有画出流程图：%s", width, source)
			}
			for _, line := range lines {
				if got := ansi.StringWidth(line); got > width {
					t.Fatalf("宽度 %d 下有一行超宽 %d：%q", width, got, ansi.Strip(line))
				}
			}
		}
	}
}

// TestParseMermaidEdgeLabels 覆盖几种边标签写法和隐式节点。
func TestParseMermaidEdgeLabels(t *testing.T) {
	source := []string{
		"flowchart TD",
		"A[开始] --> B[中间]",
		"B -- 先后顺序 --> C[结束]",
		"C -->|收尾| A",
	}
	graph, ok := parseMermaidFlowchart(source)
	if !ok {
		t.Fatal("流程图没有解析成功")
	}
	if len(graph.nodes) != 3 {
		t.Fatalf("节点数不对：%d", len(graph.nodes))
	}
	labels := make([]string, 0, len(graph.out["B"]))
	for _, edge := range graph.out["B"] {
		labels = append(labels, edge.label)
	}
	if len(labels) != 1 || labels[0] != "先后顺序" {
		t.Fatalf("`-- 文本 -->` 的标签没解析出来：%v", labels)
	}
	if edges := graph.out["C"]; len(edges) != 1 || edges[0].label != "收尾" {
		t.Fatalf("`-->|文本|` 的标签没解析出来：%v", edges)
	}
}

// TestParseMermaidIgnoresDirectives 确认样式与子图声明不会变成节点。
func TestParseMermaidIgnoresDirectives(t *testing.T) {
	source := []string{
		"flowchart LR",
		"%% 说明文字",
		"classDef hot fill:#f00",
		"A[开始] --> B[结束]",
		"class A hot",
		"style B fill:#0f0",
	}
	graph, ok := parseMermaidFlowchart(source)
	if !ok {
		t.Fatal("流程图没有解析成功")
	}
	if len(graph.nodes) != 2 {
		t.Fatalf("声明语句被当成节点了：%d", len(graph.nodes))
	}
}

// TestParseMermaidChainInOneLine 确认一行里写多条边、以及 `---` 不会被当成标签开头。
func TestParseMermaidChainInOneLine(t *testing.T) {
	source := []string{
		"flowchart LR",
		"A --> B --> C",
		"C --- D",
	}
	graph, ok := parseMermaidFlowchart(source)
	if !ok {
		t.Fatal("流程图没有解析成功")
	}
	if len(graph.nodes) != 4 {
		t.Fatalf("节点数不对：%d", len(graph.nodes))
	}
	for _, pair := range [][2]string{{"A", "B"}, {"B", "C"}, {"C", "D"}} {
		edges := graph.out[pair[0]]
		if len(edges) != 1 || edges[0].to != pair[1] || edges[0].label != "" {
			t.Fatalf("%s→%s 的边不对：%v", pair[0], pair[1], edges)
		}
	}
}

// TestRenderMermaidCycleStops 确认环上第二次出现的节点只写引用，不会无限展开。
func TestRenderMermaidCycleStops(t *testing.T) {
	source := "flowchart TD\n" +
		"    A[开始] --> B[处理]\n" +
		"    B --> C{结束了吗}\n" +
		"    C -->|否| B\n" +
		"    C -->|是| A\n"
	rendered := renderMermaidFence(t, source, 76)
	t.Logf("渲染结果：\n%s", rendered)
	if !strings.Contains(rendered, "「") {
		t.Fatalf("环上没有写成引用：\n%s", rendered)
	}
	if lines := strings.Count(rendered, "\n"); lines > 40 {
		t.Fatalf("环被展开了：%d 行", lines)
	}
}

// TestRenderMarkdownMixesMermaidAndTables 确认代码块围栏的新跟踪方式没有破坏表格、
// 其它代码块和围栏之后的正文。
func TestRenderMarkdownMixesMermaidAndTables(t *testing.T) {
	renderer := newMarkdownRenderer(40, newTheme())
	source := "| 列一 | 列二 |\n| --- | --- |\n| 一个很长很长的单元格 | 另一个很长很长的单元格 |\n\n" +
		"```mermaid\nflowchart TD\n  A[开始] --> B[结束]\n```\n\n" +
		"```go\nfunc main() {}\n```\n\n尾部说明\n"
	rendered := ansi.Strip(renderer.render(source))
	for _, want := range []string{"▼", "╭", "╯", "func main", "尾部说明", "开始", "结束"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("渲染结果缺少 %q：\n%s", want, rendered)
		}
	}
}
