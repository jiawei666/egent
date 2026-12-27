package tui

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	rpc "github.com/jiawei666/egent/entry/client"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

const (
	// maxSwitcherSessions 是会话切换器一次加载的会话数。
	maxSwitcherSessions = 50
	// switcherNewSessionID 是"新建会话"行的虚拟标识；真实会话标识都带前缀。
	switcherNewSessionID = "new-session"
	// switcherRefreshInterval 是切换器刷新会话状态的间隔。
	switcherRefreshInterval = 2 * time.Second
	// switcherMinRows 是切换器至少展示的内容行数。
	switcherMinRows = 10
	// switcherMaxRows 是切换器最多展示的内容行数。
	switcherMaxRows = 36
	// switcherWideMetaWidth 是会话行保留轮数标签所需的最小宽度。
	switcherWideMetaWidth = 40
	// switcherNoticeLinger 是切换器临时提示的展示时长。
	switcherNoticeLinger = 2 * time.Second
	// switcherCursorMark 是选中行行首的选择光标。
	switcherCursorMark = "›"
	// switcherLeadWidth 是会话行标题前的固定列数：光标与状态格各占一格，
	// 中间和后面各留一个空格。
	switcherLeadWidth = 4
)

// switcherRow 是切换器面板中的一行：目录标题或会话项。
type switcherRow struct {
	// header 是目录标题文字，非空时表示分组行。
	header string
	// index 是会话在切换器列表中的下标，分组行不使用。
	index int
	// depth 是会话在目录内的层级：0 是主会话，1 是它下面的子代理会话。
	depth int
	// current 表示该分组是当前会话所在的项目目录。
	current bool
}

// toggleSwitcher 打开或关闭会话切换器。
func (m *model) toggleSwitcher() tea.Cmd {
	if m.switcherOpen {
		m.closeSwitcher()
		return nil
	}
	return m.openSwitcher()
}

// openSwitcher 打开会话切换器，并开始加载会话和脉冲动画。
func (m *model) openSwitcher() tea.Cmd {
	m.switcherOpen = true
	m.switcherLoading = true
	m.switcherSwitching = false
	m.setDirectoryInput(false)
	m.switcherDraft = ""
	m.switcherError = nil
	m.switcherTicking = false
	m.helpVisible = false
	m.scrollTranscriptToBottom()
	return m.loadSwitcherCommand()
}

// closeSwitcher 关闭切换器并清理一次性的选择状态。
func (m *model) closeSwitcher() {
	m.switcherOpen = false
	m.switcherLoading = false
	m.switcherSwitching = false
	m.setDirectoryInput(false)
	m.switcherDraft = ""
	m.switcherError = nil
	m.switcherEntries = nil
	m.switcherSelectionID = ""
	m.switcherTicking = false
	m.switcherNotice = ""
}

// handleSwitcherKey 处理切换器打开时的按键。
//
// 面板是模态的：除选择、切换和关闭之外的按键都不落到输入框，避免在浏览
// 会话时误改草稿。
func (m *model) handleSwitcherKey(message tea.KeyMsg) (tea.Cmd, bool) {
	if m.switcherCreating {
		return m.handleSwitcherDirectoryKey(message)
	}
	switch message.String() {
	case "ctrl+c":
		if m.discardDraft() {
			m.clearQuitConfirm()
			m.closeSwitcher()
			return nil, true
		}
		return m.confirmQuit(), true
	case "esc", "tab":
		m.closeSwitcher()
		return nil, true
	case "enter":
		return m.acceptSwitcherSelection(), true
	case "delete":
		return m.closeSwitcherSelection(), true
	case "up", "ctrl+p":
		m.moveSwitcherSelection(-1)
		return nil, true
	case "down", "ctrl+n":
		m.moveSwitcherSelection(1)
		return nil, true
	}
	return nil, true
}

// beginNewSession 进入新建会话的目录输入状态。
//
// 草稿先存起来：取消输入时原样放回输入框，不在浏览会话的过程中丢掉正文。
func (m *model) beginNewSession() {
	m.setDirectoryInput(true)
	m.switcherDraft = m.composer.Value()
	m.switcherError = nil
	m.setComposerValue(m.workingDirectory)
}

// setDirectoryInput 开关目录输入模式。
//
// 目录输入复用输入框，但换成强调色加下划线的样式，并在正文上方显示
// 「工作目录」标签，避免看起来像普通草稿。
func (m *model) setDirectoryInput(active bool) {
	m.switcherCreating = active
	if active {
		m.composer.FocusedStyle.Text = m.theme.directoryInput
		return
	}
	m.composer.FocusedStyle.Text = m.theme.text
}

// handleSwitcherDirectoryKey 处理新建会话目录输入的按键。
func (m *model) handleSwitcherDirectoryKey(message tea.KeyMsg) (tea.Cmd, bool) {
	switch message.String() {
	case "enter":
		return m.confirmNewSession(), true
	case "esc":
		m.setDirectoryInput(false)
		m.switcherError = nil
		m.setComposerValue(m.switcherDraft)
		return nil, true
	case "tab":
		if completed, ok := completeDirectoryPath(m.composer.Value()); ok {
			m.setComposerValue(completed)
			m.switcherError = nil
		}
		return nil, true
	case "ctrl+c":
		if m.discardDraft() {
			m.clearQuitConfirm()
			m.setDirectoryInput(false)
			m.setComposerValue("")
			return nil, true
		}
		return m.confirmQuit(), true
	}
	// 其余按键交给输入框，光标移动、删除和行编辑沿用同一套行为。
	composer, command := m.composer.Update(message)
	m.composer = composer
	m.switcherError = nil
	m.scrollTranscriptToBottom()
	return command, true
}

// confirmNewSession 按输入的目录新建会话并关闭面板。
//
// 新会话仍是懒创建：目录记在界面上，等首条消息发送时才真正写库，
// 只打开又退出的新会话不会留下空记录。
func (m *model) confirmNewSession() tea.Cmd {
	directory := strings.TrimSpace(m.composer.Value())
	if directory == "" {
		m.switcherError = fmt.Errorf(textSwitcherDirectoryEmpty)
		return nil
	}
	expanded, err := filepath.Abs(expandHome(directory))
	if err != nil {
		m.switcherError = err
		return nil
	}
	info, err := os.Stat(expanded)
	if err != nil || !info.IsDir() {
		m.switcherError = fmt.Errorf(textSwitcherDirectoryMissing, directory)
		return nil
	}
	m.startNewSession()
	m.closeSwitcher()
	return m.applyWorkingDirectory(expanded)
}

// loadSwitcherCommand 异步加载会话列表。
func (m *model) loadSwitcherCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return switcherLoadedMessage{err: fmt.Errorf("tui: client is nil")}
		}
		entries, err := client.ListSessionEntries(ctx, maxSwitcherSessions)
		return switcherLoadedMessage{entries: entries, err: err}
	}
}

// switcherRefreshTick 安排下一次会话状态刷新。
func switcherRefreshTick() tea.Cmd {
	return tea.Tick(switcherRefreshInterval, func(time.Time) tea.Msg {
		return switcherRefreshMessage{}
	})
}

// handleSwitcherLoaded 应用加载结果，并按会话标识保持选中项不变。
//
// 首次加载后启动状态刷新计时器，之后由刷新消息自己续期，不会因为重复加载
// 叠加出多条计时链。
func (m *model) handleSwitcherLoaded(message switcherLoadedMessage) tea.Cmd {
	if !m.switcherOpen {
		return nil
	}
	m.switcherLoading = false
	m.switcherError = message.err
	if message.err == nil {
		m.switcherEntries = m.switcherCandidates(message.entries)
		m.ensureSwitcherSelection()
	}
	if m.switcherTicking {
		return nil
	}
	m.switcherTicking = true
	return switcherRefreshTick()
}

// switcherCandidates 过滤出切换器展示的会话。
//
// 子代理会话保留下来，由布局把它们挂在所属主会话下面；没有轮次的空会话
// 在列表里没有内容可看，但当前会话始终保留，保证列表里能看到自己的运行
// 状态。
func (m *model) switcherCandidates(
	entries []*egentv2.SessionSummary,
) []*egentv2.SessionSummary {
	candidates := make([]*egentv2.SessionSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.GetSession().GetTurnCount() == 0 && entry.GetSession().GetId() != m.sessionID {
			continue
		}
		candidates = append(candidates, entry)
	}
	return candidates
}

// switcherSelectionOrder 返回按界面顺序排列的可选行标识。
//
// 界面按目录重排过，方向键必须跟着这个顺序走，不能按底层的更新时间顺序，
// 否则选中项会在视觉上跳来跳去。第一项固定是"新建会话"。
func (m *model) switcherSelectionOrder() []string {
	order := make([]string, 0, len(m.switcherEntries)+1)
	order = append(order, switcherNewSessionID)
	for _, row := range m.switcherLayoutRows() {
		if row.header != "" {
			continue
		}
		entry := m.switcherEntries[row.index]
		if m.switcherSelectableEntry(entry) {
			order = append(order, entry.GetSession().GetId())
		}
	}
	return order
}

// switcherSelectedIndex 返回选中会话在列表中的下标；选中"新建会话"或没有
// 选中项时返回 -1。
func (m *model) switcherSelectedIndex() int {
	if len(m.switcherEntries) == 0 {
		return -1
	}
	for index, entry := range m.switcherEntries {
		if entry.GetSession().GetId() == m.switcherSelectionID {
			return index
		}
	}
	return -1
}

// ensureSwitcherSelection 把选中项停在一个可切换的会话上。
//
// 没有可切换的会话时落到"新建会话"行，保证面板里永远有可执行的动作。
func (m *model) ensureSwitcherSelection() {
	order := m.switcherSelectionOrder()
	if len(order) == 0 {
		m.switcherSelectionID = ""
		return
	}
	for _, id := range order {
		if id == m.switcherSelectionID {
			return
		}
	}
	// 默认停在界面上第一个顶层会话，而不是顶部的"新建会话"，也不是当前
	// 会话名下的子代理会话：刚打开面板时视线落在下一条主会话上更自然。
	if id := m.switcherFirstTopLevelID(); id != "" {
		m.switcherSelectionID = id
		return
	}
	// 只剩子代理会话可选时退一步，至少能切过去。
	if len(order) > 1 {
		m.switcherSelectionID = order[1]
		return
	}
	m.switcherSelectionID = order[0]
}

// switcherFirstTopLevelID 返回界面上第一个可选的主会话标识。
func (m *model) switcherFirstTopLevelID() string {
	for _, row := range m.switcherLayoutRows() {
		if row.header != "" || row.depth > 0 {
			continue
		}
		entry := m.switcherEntries[row.index]
		if m.switcherSelectableEntry(entry) {
			return entry.GetSession().GetId()
		}
	}
	return ""
}

// switcherSelectable 报告下标对应的会话是否可以切换。
func (m *model) switcherSelectable(index int) bool {
	if index < 0 || index >= len(m.switcherEntries) {
		return false
	}
	return m.switcherSelectableEntry(m.switcherEntries[index])
}

// switcherSelectableEntry 报告会话是否可以切换：当前会话只能看不能选。
func (m *model) switcherSelectableEntry(entry *egentv2.SessionSummary) bool {
	return entry.GetSession().GetId() != "" && entry.GetSession().GetId() != m.sessionID
}

// moveSwitcherSelection 按界面顺序在"新建会话"和可切换会话之间循环移动。
func (m *model) moveSwitcherSelection(delta int) {
	order := m.switcherSelectionOrder()
	if len(order) == 0 || delta == 0 {
		return
	}
	current := 0
	for index, id := range order {
		if id == m.switcherSelectionID {
			current = index
			break
		}
	}
	next := ((current+delta)%len(order) + len(order)) % len(order)
	m.switcherSelectionID = order[next]
}

// acceptSwitcherSelection 切换到选中的会话。
func (m *model) acceptSwitcherSelection() tea.Cmd {
	if m.switcherSwitching || m.switcherCreating {
		return nil
	}
	if m.switcherSelectionID == switcherNewSessionID {
		if m.mcpLoading {
			m.addNotice(textMCPLoadingNotice, "notice:mcp-loading")
			return nil
		}
		m.beginNewSession()
		return nil
	}
	index := m.switcherSelectedIndex()
	if !m.switcherSelectable(index) {
		return nil
	}
	entry := m.switcherEntries[index]
	m.switcherSwitching = true
	m.switcherError = nil
	return m.switchSessionCommand(entry)
}

// closeSwitcherSelection 关闭选中的会话；它随后会从列表中消失。
//
// 只做软关闭：历史仍然留在库里，只是不再出现在可切换列表里。当前会话
// 不可选，因此不会把正在用的会话关掉。
func (m *model) closeSwitcherSelection() tea.Cmd {
	index := m.switcherSelectedIndex()
	if !m.switcherSelectable(index) {
		return nil
	}
	entry := m.switcherEntries[index]
	m.switcherError = nil
	return m.closeSessionCommand(entry.GetSession().GetId(), sessionChoiceTitle(entry.Session))
}

// closeSessionCommand 异步关闭会话。
func (m *model) closeSessionCommand(sessionID string, title string) tea.Cmd {
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return switcherClosedMessage{
				sessionID: sessionID,
				title:     title,
				err:       fmt.Errorf("tui: client is nil"),
			}
		}
		return switcherClosedMessage{
			sessionID: sessionID,
			title:     title,
			err:       client.CloseSession(ctx, sessionID),
		}
	}
}

// handleSwitcherClosed 应用关闭结果：失败显示在面板里，成功后从列表移除。
func (m *model) handleSwitcherClosed(message switcherClosedMessage) tea.Cmd {
	if message.err != nil {
		m.switcherError = message.err
		return nil
	}
	remaining := make([]*egentv2.SessionSummary, 0, len(m.switcherEntries))
	for _, entry := range m.switcherEntries {
		if entry.GetSession().GetId() == message.sessionID {
			continue
		}
		remaining = append(remaining, entry)
	}
	m.switcherEntries = remaining
	m.ensureSwitcherSelection()
	if !m.switcherOpen {
		return nil
	}
	// 结果只用面板里的临时提示表达，不写进 transcript；提示到期后自动消失。
	m.switcherNoticeSeq++
	seq := m.switcherNoticeSeq
	m.switcherNotice = fmt.Sprintf(textSwitcherClosedFormat, message.title)
	// 重新读一次列表，让关闭结果和其他进程的变化一起刷新。
	return tea.Batch(
		m.loadSwitcherCommand(),
		tea.Tick(switcherNoticeLinger, func(time.Time) tea.Msg {
			return switcherNoticeExpiredMessage{seq: seq}
		}),
	)
}

// switcherTitle 返回切换面板的标题行文字。
func (m *model) switcherTitle() string {
	if m.switcherCreating {
		return textSwitcherNewSessionTitle
	}
	groups := m.switcherGroupCount()
	if groups == 0 {
		return textSwitcherTitle
	}
	return fmt.Sprintf(textSwitcherTitleFormat, groups)
}

// switcherGroupCount 统计当前列表中不同项目目录的数量。
func (m *model) switcherGroupCount() int {
	seen := make(map[string]struct{}, 4)
	for _, entry := range m.switcherEntries {
		seen[strings.TrimSpace(entry.GetSession().GetWorkingDir())] = struct{}{}
	}
	return len(seen)
}

// switcherRows 返回面板可以显示的内容行数，不含标题和提示行。
//
// 面板随终端高度变高：会话多的时候一次能看到更多行，同时保留输入卡片和
// 底部信息的空间。
func (m *model) switcherRows() int {
	// 预留标题、提示和固定的"新建会话"行，剩余空间给会话窗口。
	rows := max(switcherMinRows, m.height-9)
	return min(rows, switcherMaxRows)
}

// switcherView 渲染输入框上方的会话切换面板。
func (m *model) switcherView(width int) string {
	if !m.switcherOpen {
		return ""
	}
	width = max(1, width)
	indent, _, contentWidth := composerLayout(width)
	prefix := strings.Repeat(" ", min(indent+2, max(0, width-1)))
	menuWidth := max(1, min(contentWidth, width-ansi.StringWidth(prefix)))
	lines := make([]string, 0, m.switcherRows()+2)
	lines = append(lines, prefix+m.theme.tool.Render(
		ansi.Truncate(m.switcherTitle(), menuWidth, "…"),
	))
	switch {
	case m.switcherCreating:
		// 目录在下面的输入框里编辑，面板只保留标题和操作提示。
	case m.switcherLoading:
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(textSwitcherLoading, menuWidth, "…"),
		))
	default:
		lines = append(lines, m.switcherRowsView(prefix, menuWidth)...)
	}
	if m.switcherError != nil {
		lines = append(lines, prefix+m.theme.error.Render(
			ansi.Truncate(m.switcherError.Error(), menuWidth, "…"),
		))
	}
	if m.switcherNotice != "" {
		lines = append(lines, prefix+m.theme.success.Render(
			ansi.Truncate(m.switcherNotice, menuWidth, "…"),
		))
	}
	hint := textSwitcherHint
	switch {
	case m.switcherCreating:
		hint = textSwitcherDirectoryHint
	case m.switcherSwitching:
		hint = textSwitcherSwitching
	}
	lines = append(lines, prefix+m.theme.faint.Render(
		ansi.Truncate(hint, menuWidth, "…"),
	))
	return strings.Join(lines, "\n")
}

// switcherRowsView 渲染"新建会话"入口和按项目目录分组的会话行。
//
// "新建会话"固定在第一行、不参与滚动，选中项始终留在可见范围内。
func (m *model) switcherRowsView(prefix string, width int) []string {
	newSessionLine := m.switcherTextLine(
		prefix,
		textSessionStatusBlank,
		textSwitcherNewSession,
		width,
		m.switcherSelectionID == switcherNewSessionID,
	)
	rows := m.switcherLayoutRows()
	selected := m.switcherSelectedIndex()
	selectedLine := 0
	for index, row := range rows {
		if row.header == "" && row.index == selected {
			selectedLine = index
			break
		}
	}
	visible := m.switcherRows()
	start := 0
	if len(rows) > visible {
		start = min(max(0, selectedLine-visible/2), len(rows)-visible)
		// 不要把一组会话的目录标题切在窗口上方。
		if start > 1 && rows[start].header == "" && rows[start-1].header != "" {
			start--
		}
	}
	end := min(start+visible, len(rows))
	lines := make([]string, 0, end-start)
	for _, row := range rows[start:end] {
		if row.header != "" {
			style := m.theme.muted
			if row.current {
				style = m.theme.directory
			}
			lines = append(lines, prefix+style.Render(
				ansi.Truncate(row.header, width, "…"),
			))
			continue
		}
		entry := m.switcherEntries[row.index]
		lines = append(lines, m.switcherSessionLine(
			prefix,
			entry,
			m.switcherRowText(entry, row.depth, width),
			width,
			row.index == selected,
		))
	}
	return append([]string{newSessionLine}, lines...)
}

// switcherLayoutRows 把会话列表展开成带目录标题的渲染行。
//
// 会话按更新时间倒序，同一目录的会话可能被别的目录隔开，因此先按目录归组
// 再展开：每个目录只出现一个标题，组的顺序取该目录最近一次出现的位置。
// 子代理会话紧跟在所属主会话后面，缩进一层；父会话不在本次加载范围内时
// 退回顶层，免得它从列表里消失。
func (m *model) switcherLayoutRows() []switcherRow {
	indexByID := make(map[string]int, len(m.switcherEntries))
	for index, entry := range m.switcherEntries {
		indexByID[entry.GetSession().GetId()] = index
	}
	children := make(map[string][]int, 4)
	topLevel := make([]int, 0, len(m.switcherEntries))
	for index, entry := range m.switcherEntries {
		parent := entry.GetSession().GetParentSessionId()
		if parent == "" || parent == entry.GetSession().GetId() {
			topLevel = append(topLevel, index)
			continue
		}
		if _, exists := indexByID[parent]; !exists {
			topLevel = append(topLevel, index)
			continue
		}
		children[parent] = append(children[parent], index)
	}

	order := make([]string, 0, 4)
	groups := make(map[string][]int, 4)
	for _, index := range topLevel {
		directory := strings.TrimSpace(m.switcherEntries[index].GetSession().GetWorkingDir())
		if _, exists := groups[directory]; !exists {
			order = append(order, directory)
		}
		groups[directory] = append(groups[directory], index)
	}

	rows := make([]switcherRow, 0, len(m.switcherEntries)+len(order))
	currentProject := strings.TrimSpace(m.workingDirectory)
	for _, directory := range order {
		rows = append(rows, switcherRow{
			header:  switcherDirectoryLabel(directory),
			current: directory != "" && directory == currentProject,
		})
		for _, index := range groups[directory] {
			rows = append(rows, switcherRow{index: index})
			for _, child := range children[m.switcherEntries[index].GetSession().GetId()] {
				rows = append(rows, switcherRow{index: child, depth: 1})
			}
		}
	}
	return rows
}

// switcherStatusMark 返回会话行首的状态格文字，空闲会话留白。
func switcherStatusMark(entry *egentv2.SessionSummary) string {
	if summaryStatus(entry) != egentv2.TurnStatus_TURN_STATUS_RUNNING {
		return textSessionStatusBlank
	}
	return textSessionRunningMark
}

// switcherStatus 渲染会话行首的运行状态格。
//
// 运行中的会话显示呼吸的圆点（和工具行同一套字形与动画），
// 空闲会话留白，不画占位符号。当前会话同样显示运行状态：正在跑的会话
// 和能不能选是两件事。
func (m *model) switcherStatus(entry *egentv2.SessionSummary) string {
	if mark := switcherStatusMark(entry); mark != textSessionStatusBlank {
		return m.runDotStyle().Render(mark)
	}
	return textSessionStatusBlank
}

// switcherRowText 是一行会话渲染前的各部分文字。
type switcherRowText struct {
	// branch 是子代理会话行首的树形分支，主会话为空。
	branch string
	// title 是会话标题。
	title string
	// current 是当前会话的标记文字，其他会话为空。
	current string
	// meta 是轮数与更新时刻标签。
	meta string
}

// switcherRowText 组合一行会话的标题、当前会话标记和右侧标签。
//
// 窄终端下省掉轮数，把宽度留给会话标题。
func (m *model) switcherRowText(
	entry *egentv2.SessionSummary,
	depth int,
	width int,
) switcherRowText {
	text := switcherRowText{title: sessionChoiceTitle(entry.Session)}
	if depth > 0 {
		text.branch = textSwitcherBranch
	}
	if entry.GetSession().GetId() == m.sessionID {
		text.current = textSwitcherCurrent
	}
	text.meta = switcherEntryMeta(entry.Session, width >= switcherWideMetaWidth)
	return text
}

// switcherSessionLine 渲染一行会话：选中光标、运行状态、树形分支和正文。
//
// 当前会话用强调色标题和强调色标记突出，不再整行压暗：压暗会让人第一眼
// 认不出自己在哪个会话。
func (m *model) switcherSessionLine(
	prefix string,
	entry *egentv2.SessionSummary,
	text switcherRowText,
	width int,
	selected bool,
) string {
	// 行首是选中光标、状态格和两处空格，子会话另加一层树形缩进。
	available := max(1, width-switcherLeadWidth-lipgloss.Width(text.branch))
	branch := ""
	if text.branch != "" {
		branch = text.branch + " "
	}
	tags := text.tags()
	title := text.title
	if tags != "" {
		title = ansi.Truncate(title, max(1, available-lipgloss.Width(tags)-2), "…")
	} else {
		title = ansi.Truncate(title, available, "…")
	}
	gap := strings.Repeat(" ", max(1,
		available-lipgloss.Width(title)-lipgloss.Width(tags)))
	body := ansi.Truncate(title+gap+tags, available, "…")
	if selected {
		// 选中行铺满整行，背景色一直延伸到行尾。光标、状态格和正文分开
		// 渲染：把带样式的文字嵌进另一层样式里，内层的复位序列会把底色
		// 提前清掉，高亮中间就断开一格。
		mark := m.theme.menuSelectedMarker.Render(switcherStatusMark(entry))
		row := branch + body +
			strings.Repeat(" ", max(0, available-lipgloss.Width(body)))
		return prefix + m.theme.menuSelectedMarker.Render(switcherCursorMark) +
			m.theme.menuSelected.Render(" ") + mark +
			m.theme.menuSelected.Render(" "+row)
	}
	titleStyle := m.theme.muted
	if text.current != "" {
		titleStyle = m.theme.directory
	}
	lead := m.switcherStatus(entry) + " "
	if branch != "" {
		lead += m.theme.faint.Render(branch)
	}
	return prefix + "  " + lead +
		titleStyle.Render(title) + gap + m.switcherTagsText(text)
}

// switcherTextLine 渲染一行没有状态标签的条目，用于"新建会话"入口。
func (m *model) switcherTextLine(
	prefix string,
	status string,
	body string,
	width int,
	selected bool,
) string {
	available := max(1, width-switcherLeadWidth)
	body = ansi.Truncate(body, available, "…")
	if selected {
		body += strings.Repeat(" ", max(0, available-lipgloss.Width(body)))
		return prefix + m.theme.menuSelectedMarker.Render(switcherCursorMark) +
			m.theme.menuSelected.Render(" "+status+" "+body)
	}
	return prefix + "  " + status + " " + m.theme.muted.Render(body)
}

// switcherTagsText 按样式渲染右侧标签：当前会话标记用强调色，其余保持弱化。
func (m *model) switcherTagsText(text switcherRowText) string {
	if text.current == "" {
		if text.meta == "" {
			return ""
		}
		return m.theme.faint.Render(text.meta)
	}
	tag := m.theme.directory.Bold(true).Render(text.current)
	if text.meta == "" {
		return tag
	}
	return tag + m.theme.faint.Render(textSwitcherTagSeparator+text.meta)
}

// tags 返回当前会话标记和普通标签拼成的右侧文字。
func (t switcherRowText) tags() string {
	switch {
	case t.current == "":
		return t.meta
	case t.meta == "":
		return t.current
	default:
		return t.current + textSwitcherTagSeparator + t.meta
	}
}

// switcherEntryMeta 组合会话行的轮数和不含日期的更新时刻。
//
// 窄终端下省掉轮数，把宽度留给会话标题。
func switcherEntryMeta(session *egentv2.Session, withTurnCount bool) string {
	tags := make([]string, 0, 2)
	if withTurnCount && session.GetTurnCount() > 0 {
		tags = append(tags, fmt.Sprintf(textSwitcherTurnCount, session.GetTurnCount()))
	}
	updatedAt := timeValue(session.GetUpdatedAt())
	if updatedAt.IsZero() {
		updatedAt = timeValue(session.GetCreatedAt())
	}
	if !updatedAt.IsZero() {
		tags = append(tags, switcherTimeLabel(updatedAt, time.Now()))
	}
	return strings.Join(tags, textSwitcherTagSeparator)
}

// switcherTimeLabel 把更新时刻压成紧凑标签：当天显示时分，更早显示月日。
func switcherTimeLabel(updatedAt time.Time, now time.Time) string {
	if updatedAt.Year() == now.Year() &&
		updatedAt.YearDay() == now.YearDay() {
		return updatedAt.Format("15:04")
	}
	return updatedAt.Format("01-02")
}

// switcherDirectoryLabel 把工作目录压成带 ~ 的展示文字。
func switcherDirectoryLabel(directory string) string {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return textSwitcherUnknownDirectory
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, found := strings.CutPrefix(directory, home); found {
			if rest == "" {
				return "~"
			}
			if strings.HasPrefix(rest, "/") {
				return "~" + rest
			}
		}
	}
	return directory
}

// holdSessionCommand 打开或切换会话时只尝试普通持有。
func (m *model) holdSessionCommand(sessionID string) tea.Cmd {
	return m.requestHold(sessionID, false)
}

// requestHold 将异步结果绑定到发起请求的会话。
func (m *model) requestHold(sessionID string, takeover bool) tea.Cmd {
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil || sessionID == "" {
			return sessionHoldMessage{sessionID: sessionID}
		}
		if takeover {
			return sessionHoldMessage{sessionID: sessionID, takeover: true, err: client.TakeoverSession(ctx, sessionID)}
		}
		return sessionHoldMessage{
			sessionID: sessionID,
			err:       client.HoldSession(ctx, sessionID),
		}
	}
}

// handleSessionHold 处理取得持有的结果：被别的进程占着时立刻锁住输入框。
func (m *model) handleSessionHold(message sessionHoldMessage) {
	if message.sessionID != m.sessionID {
		return
	}
	if message.err == nil {
		m.occupancy = egentv2.Occupancy_OCCUPANCY_LOCAL
		return
	}
	occupied := m.lockIfOccupied(message.err)
	if message.takeover {
		m.addNotice(message.err.Error(), "notice:takeover")
		m.scrollTranscriptToBottom()
		return
	}
	if occupied {
		return
	}
	slog.Warn(
		"tui hold session failed",
		"session_id", message.sessionID,
		"error", message.err,
	)
}

// lockIfOccupied 在持有权交接后收到写入拒绝时锁住输入框。
func (m *model) lockIfOccupied(err error) bool {
	if rpc.ReasonOf(err) != egentv2.Reason_REASON_SESSION_OCCUPIED {
		return false
	}
	m.occupancy = egentv2.Occupancy_OCCUPANCY_OTHER_KERNEL
	return true
}

// inputLocked 报告输入框是否因为会话被其他进程占用而封住。
func (m *model) inputLocked() bool {
	return m.occupancy == egentv2.Occupancy_OCCUPANCY_OTHER_KERNEL
}

// loadOccupancyCommand 异步检查当前会话是否被其他进程占用。
func (m *model) loadOccupancyCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	sessionID := m.sessionID
	return func() tea.Msg {
		if client == nil || sessionID == "" {
			return occupancyLoadedMessage{}
		}
		occupancy, err := client.SessionOccupancy(ctx, sessionID)
		return occupancyLoadedMessage{sessionID: sessionID, occupancy: occupancy, err: err}
	}
}

// handleOccupancyLoaded 应用一次按需的占用检查结果。
//
// 占用状态只在打开会话时读取、以及用户主动请求时刷新，不做后台轮询；
// 对面释放后按一次 Ctrl+G 就能恢复输入并重新取得持有。
func (m *model) handleOccupancyLoaded(message occupancyLoadedMessage) tea.Cmd {
	if message.sessionID != m.sessionID {
		return nil
	}
	if message.err != nil {
		slog.Warn(
			"tui session occupancy check failed",
			"session_id", m.sessionID,
			"error", message.err,
		)
		return nil
	}
	m.occupancy = message.occupancy
	if message.occupancy == egentv2.Occupancy_OCCUPANCY_OTHER_KERNEL {
		return nil
	}
	// 占用已经释放，顺手把这个会话的持有拿回来。
	return m.holdSessionCommand(m.sessionID)
}
