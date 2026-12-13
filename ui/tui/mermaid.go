package tui

import (
	"html"
	"regexp"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	// mermaidMinBoxText 是节点框还能放下内容的最小文字宽度，再窄就画不下。
	mermaidMinBoxText = 6
	// mermaidBranchIndent 是分叉子图相对分支竖线的缩进列数。
	mermaidBranchIndent = 4
	// mermaidMinWidth 是排版流程图的最小可用宽度。
	mermaidMinWidth = 24
)

// mermaidLinkBody 是 flowchart 连接符的正则主体。
//
// 覆盖 `-->` `---` `--x` `--o` `==>` `===` `-.->` `~~~` 与前导 `<`。
const mermaidLinkBody = `<?(?:-{2,}[>xo]?|={2,}[>xo]?|-\.+-?[>xo]?|~{3,})`

// mermaidLinkPattern 匹配文本开头的连接符。
var mermaidLinkPattern = regexp.MustCompile("^" + mermaidLinkBody)

// mermaidLinkSearchPattern 在一段文本里找下一个连接符，用来切出 `-- 标签 -->` 的标签。
var mermaidLinkSearchPattern = regexp.MustCompile(mermaidLinkBody)

// mermaidLabelLinkOpeners 是「后面跟标签文本」的连接符写法。
//
// mermaid 用短横线数量区分两种意思：`--` 后面是标签，`---` 本身就是一条连线。
var mermaidLabelLinkOpeners = map[string]bool{
	"--": true, "==": true, "-.": true,
}

// mermaidBreakPattern 匹配节点标签里的换行标记。
var mermaidBreakPattern = regexp.MustCompile(`(?i)<br\s*/?>`)

// mermaidDirections 是 flowchart 的方向声明；终端里一律竖排，声明不参与排版。
var mermaidDirections = map[string]bool{
	"LR": true, "RL": true, "TB": true, "TD": true, "BT": true,
}

// mermaidSkipKeywords 是不参与绘图的 flowchart 语句关键字。
var mermaidSkipKeywords = []string{
	"subgraph", "end", "style", "classdef", "class", "click",
	"linkstyle", "direction", "acctitle", "accdescr",
}

// mermaidNode 是流程图里的一个节点。
type mermaidNode struct {
	// id 是源文本里的节点标识。
	id string
	// label 是节点框里逐行显示的文本。
	label []string
}

// mermaidEdge 是一条带可选标签的边。
type mermaidEdge struct {
	// to 是终点节点标识。
	to string
	// label 是画在连接符上的文字。
	label string
}

// mermaidGraph 是 flowchart 的解析结果，保留声明顺序以便渲染稳定。
type mermaidGraph struct {
	// nodes 按首次出现顺序保存节点。
	nodes []*mermaidNode
	// byID 按标识查找节点。
	byID map[string]*mermaidNode
	// out 按起点保存出边。
	out map[string][]mermaidEdge
	// in 记录每个节点的入边数，用来区分单链和分叉汇聚。
	in map[string]int
}

// mermaidToken 是语句里按顺序排好的节点和连接符。
type mermaidToken struct {
	// link 为真表示这是连接符，否则是节点片段。
	link bool
	// text 是节点原始片段或连接符本身。
	text string
	// label 是连接符后面的 |标签|。
	label string
}

// mermaidRenderer 把解析好的流程图排成终端竖排图。
type mermaidRenderer struct {
	// graph 是待渲染的流程图。
	graph *mermaidGraph
	// width 是可用的显示宽度。
	width int
	// faint 用来画框线和连接符。
	faint lipgloss.Style
	// muted 用来画边上的文字。
	muted lipgloss.Style
	// textWidth 是所有节点框共用的文字宽度，让同一层的框对齐。
	textWidth int
	// rendered 记录画过的节点，环与汇聚点第二次出现只写引用。
	rendered map[string]bool
}

// renderMermaidDiagram 把 mermaid 流程图源码画成终端图。
//
// 只处理 flowchart/graph：终端里竖排比横排好读，方向声明不改变排版。
// 其它图表类型、解析不出节点或没有围栏语言时返回 false，让调用方保留
// 原始代码块，避免把看不懂的内容悄悄换掉。
func renderMermaidDiagram(body []string, width int, uiTheme theme) ([]string, bool) {
	graph, ok := parseMermaidFlowchart(body)
	if !ok {
		return nil, false
	}
	r := &mermaidRenderer{
		graph:    graph,
		width:    max(mermaidMinWidth, width),
		faint:    uiTheme.faint,
		muted:    uiTheme.muted,
		rendered: make(map[string]bool),
	}
	for _, node := range graph.nodes {
		for _, line := range node.label {
			r.textWidth = max(r.textWidth, ansi.StringWidth(line))
		}
	}
	lines := make([]string, 0, len(graph.nodes)*4)
	for _, node := range graph.nodes {
		if graph.in[node.id] > 0 || r.rendered[node.id] {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, r.renderNode(node, 0)...)
	}
	// 全是环、或者某个环挂在别的环上时没有根节点，从剩下的第一个节点接着画。
	for _, node := range graph.nodes {
		if r.rendered[node.id] {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, r.renderNode(node, 0)...)
	}
	return lines, true
}

// parseMermaidFlowchart 解析 flowchart/graph 子集。
//
// 语料来自模型输出，按「画得下就画、读不懂就放弃」处理：认不出的语句直接跳过，
// 但整段没有 flowchart 头或没有任何节点时判定失败。
func parseMermaidFlowchart(body []string) (*mermaidGraph, bool) {
	graph := &mermaidGraph{
		byID: make(map[string]*mermaidNode),
		out:  make(map[string][]mermaidEdge),
		in:   make(map[string]int),
	}
	header := false
	for _, line := range body {
		for _, statement := range splitMermaidStatements(line) {
			if !header {
				rest, ok := splitMermaidHeader(statement)
				if !ok {
					return nil, false
				}
				header = true
				if rest != "" {
					graph.applyStatement(rest)
				}
				continue
			}
			graph.applyStatement(statement)
		}
	}
	if !header || len(graph.nodes) == 0 {
		return nil, false
	}
	return graph, true
}

// splitMermaidHeader 确认语句以 flowchart/graph 开头，并去掉方向声明。
func splitMermaidHeader(statement string) (rest string, ok bool) {
	for _, candidate := range []string{"flowchart", "graph"} {
		if !strings.HasPrefix(statement, candidate) {
			continue
		}
		rest = strings.TrimSpace(statement[len(candidate):])
		if fields := strings.Fields(rest); len(fields) > 0 && mermaidDirections[fields[0]] {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, fields[0]))
		}
		return rest, true
	}
	return "", false
}

// splitMermaidStatements 按分号拆分一行里的多条语句，并去掉 %% 注释。
func splitMermaidStatements(line string) []string {
	line = trimMermaidComment(line)
	statements := make([]string, 0, 1)
	var current strings.Builder
	quoted := false
	for _, char := range line {
		switch {
		case char == '"':
			quoted = !quoted
		case !quoted && char == ';':
			if statement := strings.TrimSpace(current.String()); statement != "" {
				statements = append(statements, statement)
			}
			current.Reset()
			continue
		}
		current.WriteRune(char)
	}
	if statement := strings.TrimSpace(current.String()); statement != "" {
		statements = append(statements, statement)
	}
	return statements
}

// trimMermaidComment 去掉 %% 开头的注释内容，引号内的 %% 保留。
func trimMermaidComment(line string) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "%%") {
		return ""
	}
	quoted := false
	for index := 0; index+1 < len(line); index++ {
		switch {
		case line[index] == '"':
			quoted = !quoted
		case !quoted && line[index] == '%' && line[index+1] == '%':
			return line[:index]
		}
	}
	return line
}

// applyStatement 把一条语句里的节点声明和边并入图。
func (g *mermaidGraph) applyStatement(statement string) {
	trimmed := strings.TrimSpace(statement)
	if trimmed == "" {
		return
	}
	first := strings.ToLower(strings.Fields(trimmed)[0])
	for _, keyword := range mermaidSkipKeywords {
		if first == keyword {
			return
		}
	}
	tokens := tokenizeMermaidStatement(trimmed)
	if len(tokens) == 0 || tokens[0].link {
		return
	}
	from := g.nodeOf(tokens[0].text)
	for index := 1; index+1 < len(tokens); index += 2 {
		link := tokens[index]
		if !link.link || tokens[index+1].link {
			return
		}
		from = g.addEdge(from, tokens[index+1].text, link.label)
	}
}

// addEdge 登记一条边并返回终点节点。
func (g *mermaidGraph) addEdge(from *mermaidNode, target string, label string) *mermaidNode {
	to := g.nodeOf(target)
	g.out[from.id] = append(g.out[from.id], mermaidEdge{
		to:    to.id,
		label: label,
	})
	g.in[to.id]++
	return to
}

// nodeOf 取出节点，首次出现时创建；带形状的片段会覆盖节点标签。
func (g *mermaidGraph) nodeOf(token string) *mermaidNode {
	id, label := parseMermaidNodeToken(token)
	node := g.byID[id]
	if node == nil {
		node = &mermaidNode{id: id, label: []string{id}}
		g.byID[id] = node
		g.nodes = append(g.nodes, node)
	}
	if len(label) > 0 {
		node.label = label
	}
	return node
}

// tokenizeMermaidStatement 把一条语句拆成节点与连接符交替的片段。
func tokenizeMermaidStatement(statement string) []mermaidToken {
	tokens := make([]mermaidToken, 0, 4)
	rest := statement
	for {
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			return tokens
		}
		if token, ok := matchMermaidNodeToken(rest); ok {
			tokens = append(tokens, mermaidToken{text: token})
			rest = rest[len(token):]
			continue
		}
		link := mermaidLinkPattern.FindString(rest)
		if link == "" {
			return nil
		}
		token := mermaidToken{link: true, text: link}
		rest = rest[len(link):]
		if strings.HasPrefix(rest, "|") {
			if end := strings.Index(rest[1:], "|"); end >= 0 {
				token.label = strings.TrimSpace(rest[1 : end+1])
				rest = rest[end+2:]
			}
		}
		// `A -- 标签 --> B`：`--` 后面不是节点，是直到下一个连接符的标签文本。
		if mermaidLabelLinkOpeners[link] {
			if index := mermaidLinkSearchPattern.FindStringIndex(rest); index != nil {
				label := strings.TrimSpace(rest[:index[0]])
				following := rest[index[0]:index[1]]
				if label != "" {
					token.label = strings.TrimSpace(strings.Trim(label, `"'`))
					token.text = following
					rest = rest[index[1]:]
				}
			}
		}
		tokens = append(tokens, token)
	}
}

// matchMermaidNodeToken 从文本开头匹配一个节点片段（标识加可选形状括号）。
func matchMermaidNodeToken(text string) (string, bool) {
	index := mermaidNodeIDLen(text)
	if index == 0 {
		return "", false
	}
	end := index
	if end < len(text) && strings.ContainsRune("[({>", rune(text[end])) {
		end++
		for end < len(text) && !strings.ContainsRune(")]}", rune(text[end])) {
			end++
		}
		for end < len(text) && strings.ContainsRune(")]}", rune(text[end])) {
			end++
		}
	}
	return text[:end], true
}

// mermaidNodeIDLen 返回节点片段开头标识的字节长度。
func mermaidNodeIDLen(text string) int {
	index := 0
	for index < len(text) && isMermaidIDRune(rune(text[index])) {
		// 标识里的短横线只在后面还有短横线或点时让位给连接符。
		if text[index] == '-' && index+1 < len(text) &&
			(text[index+1] == '-' || text[index+1] == '.' || text[index+1] == '=') {
			break
		}
		index++
	}
	return index
}

// isMermaidIDRune 判断字符能否出现在节点标识里。
func isMermaidIDRune(char rune) bool {
	switch {
	case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
		return true
	case char == '_', char == '-', char == '.':
		return true
	}
	return false
}

// parseMermaidNodeToken 拆出节点标识和标签行。
func parseMermaidNodeToken(token string) (string, []string) {
	index := mermaidNodeIDLen(token)
	id, rest := token[:index], token[index:]
	if rest == "" || strings.HasPrefix(rest, "::") ||
		!strings.ContainsRune("[({>", rune(rest[0])) {
		return id, nil
	}
	end := strings.LastIndexAny(rest, ")]}")
	if end < 1 {
		end = len(rest)
	}
	return id, mermaidLabelLines(rest[1:end])
}

// mermaidLabelLines 把标签文本拆成逐行显示的段落。
func mermaidLabelLines(text string) []string {
	text = html.UnescapeString(text)
	text = mermaidBreakPattern.ReplaceAllString(text, "\n")
	text = strings.ReplaceAll(text, `\n`, "\n")
	lines := make([]string, 0, 2)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		line = strings.Trim(line, `"'`)
		line = strings.TrimSpace(strings.Trim(line, "[](){}"))
		line = strings.TrimSpace(strings.Trim(line, `"'`))
		if line == "" {
			continue
		}
		line = strings.ReplaceAll(line, "**", "")
		lines = append(lines, strings.ReplaceAll(line, "`", ""))
	}
	return lines
}

// renderNode 画出一个节点和它后面的子图，返回逐行结果。
func (r *mermaidRenderer) renderNode(node *mermaidNode, indent int) []string {
	r.rendered[node.id] = true
	lines, trunk := r.renderBox(node, indent)
	edges := r.graph.out[node.id]
	// 单链：一条出边、终点只有这一个前驱，画成竖排框链。
	if len(edges) == 1 && r.graph.in[edges[0].to] == 1 && !r.rendered[edges[0].to] {
		lines = append(lines, r.chainLines(edges[0], trunk)...)
		return append(lines, r.renderNode(r.graph.byID[edges[0].to], indent)...)
	}
	if len(edges) == 0 {
		return lines
	}
	// 分叉或汇聚：子图画在分支竖线右侧，汇聚点第二次出现时只写引用。
	for index, edge := range edges {
		last := index == len(edges)-1
		gutter := "├─▶"
		if last {
			gutter = "└─▶"
		}
		label := strings.TrimSpace(edge.label)
		line := strings.Repeat(" ", trunk) + r.faint.Render(gutter)
		if label != "" {
			line += " " + r.muted.Render(label)
		}
		child := r.graph.byID[edge.to]
		childIndent := trunk + mermaidBranchIndent
		if child == nil || r.rendered[child.id] ||
			childIndent+mermaidMinBoxText+3 > r.width {
			lines = append(lines, line+" "+r.muted.Render("「"+mermaidNodeName(child)+"」"))
			continue
		}
		childLines := r.renderNode(child, childIndent)
		if label == "" && len(childLines) > 0 {
			// 没有标签时把子框顶边接在箭头上，避免出现一个空悬的箭头。
			head := line + " " + stripIndent(childLines[0], childIndent)
			lines = append(lines, head)
			lines = append(lines, r.gutterLines(childLines[1:], trunk, childIndent, last)...)
			continue
		}
		lines = append(lines, line)
		lines = append(lines, r.gutterLines(childLines, trunk, childIndent, last)...)
	}
	return lines
}

// renderBox 画出节点框，返回框的行和下方连接符所在的列。
func (r *mermaidRenderer) renderBox(node *mermaidNode, indent int) ([]string, int) {
	// 框宽 = 缩进 + 文字宽 + 3（两侧边框和一个内边距格），必须落在可用宽度内。
	textWidth := min(max(r.textWidth, 1), max(mermaidMinBoxText, r.width-indent-3))
	inner := textWidth + 1
	pad := strings.Repeat(" ", indent)
	lines := make([]string, 0, len(node.label)+2)
	lines = append(lines, pad+r.faint.Render("┌"+strings.Repeat("─", inner)+"┐"))
	wrapped := make([]string, 0, len(node.label))
	for _, line := range node.label {
		wrapped = append(wrapped, markdownTableCellLines(line, textWidth)...)
	}
	if len(wrapped) == 0 {
		wrapped = append(wrapped, "")
	}
	for _, line := range wrapped {
		fill := strings.Repeat(" ", max(0, inner-1-ansi.StringWidth(line)))
		lines = append(
			lines,
			pad+r.faint.Render("│")+" "+line+fill+r.faint.Render("│"),
		)
	}
	// 有出边时底边中间留一个 ┬，连接符从这里往下走；叶子节点画成普通底边。
	center := inner / 2
	if len(r.graph.out[node.id]) == 0 {
		lines = append(lines, pad+r.faint.Render("└"+strings.Repeat("─", inner)+"┘"))
		return lines, indent + 1 + center
	}
	lines = append(lines, pad+r.faint.Render(
		"└"+strings.Repeat("─", center)+"┬"+strings.Repeat("─", inner-center-1)+"┘",
	))
	return lines, indent + 1 + center
}

// chainLines 画出单链连接符：竖线加标签，最后落到箭头。
func (r *mermaidRenderer) chainLines(edge mermaidEdge, trunk int) []string {
	lines := make([]string, 0, 3)
	pad := strings.Repeat(" ", trunk)
	if label := strings.TrimSpace(edge.label); label != "" {
		available := max(mermaidMinBoxText, r.width-trunk-2)
		for _, line := range mermaidLabelLines(label) {
			for _, wrapped := range markdownTableCellLines(line, available) {
				lines = append(lines, pad+r.faint.Render("│")+" "+r.muted.Render(wrapped))
			}
		}
	}
	return append(lines, pad+r.faint.Render("▼"))
}

// gutterLines 给分叉下面的子图左侧补一条延续竖线。
func (r *mermaidRenderer) gutterLines(lines []string, trunk int, childIndent int, last bool) []string {
	prefix := strings.Repeat(" ", childIndent)
	if !last {
		prefix = strings.Repeat(" ", trunk) + r.faint.Render("│") +
			strings.Repeat(" ", max(0, childIndent-trunk-1))
	}
	output := make([]string, 0, len(lines))
	for _, line := range lines {
		output = append(output, prefix+stripIndent(line, childIndent))
	}
	return output
}

// stripIndent 去掉一行开头最多 count 个空格。
func stripIndent(line string, count int) string {
	if count <= 0 || len(line) < count || strings.TrimSpace(line[:count]) != "" {
		return strings.TrimLeft(line, " ")
	}
	return line[count:]
}

// mermaidNodeName 返回节点在图里引用的名字。
func mermaidNodeName(node *mermaidNode) string {
	if node == nil {
		return "?"
	}
	if len(node.label) > 0 {
		return node.label[0]
	}
	return node.id
}
