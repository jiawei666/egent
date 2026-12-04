package tui

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/jiawei666/egent/runtime"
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
)

// switcherRow 是切换器面板中的一行：目录标题或会话项。
type switcherRow struct {
	// header 是目录标题文字，非空时表示分组行。
	header string
	// index 是会话在切换器列表中的下标，分组行不使用。
	index int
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
			m.closeSwitcher()
			return nil, true
		}
		return tea.Quit, true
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
			m.setDirectoryInput(false)
			m.setComposerValue("")
			return nil, true
		}
		return tea.Quit, true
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
	expanded := expandHome(directory)
	info, err := os.Stat(expanded)
	if err != nil || !info.IsDir() {
		m.switcherError = fmt.Errorf(textSwitcherDirectoryMissing, directory)
		return nil
	}
	m.startNewSession()
	m.workingDirectory = expanded
	m.gitBranch = detectGitBranch(m.ctx, expanded)
	m.closeSwitcher()
	return nil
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

// switcherCandidates 过滤出切换器展示的顶层会话。
//
// 子代理会话属于所属主会话，仍走 /subagent；没有轮次的空会话在列表里没有
// 内容可看，但当前会话始终保留，保证列表里能看到自己的运行状态。
func (m *model) switcherCandidates(
	entries []runtime.SessionEntry,
) []runtime.SessionEntry {
	candidates := make([]runtime.SessionEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Session.ParentSessionID != "" {
			continue
		}
		if entry.Session.TurnCount == 0 && entry.Session.ID != m.sessionID {
			continue
		}
		candidates = append(candidates, entry)
	}
	return candidates
}

// switcherRowCount 返回包含"新建会话"行的总行数。
func (m *model) switcherRowCount() int {
	return len(m.switcherEntries) + 1
}

// switcherIndexID 返回第 index 行对应的选中标识。
func (m *model) switcherIndexID(index int) string {
	if index == 0 {
		return switcherNewSessionID
	}
	return m.switcherEntries[index-1].Session.ID
}

// switcherSelectionIndex 返回选中项在行空间中的下标；没有选中项时返回 -1。
func (m *model) switcherSelectionIndex() int {
	if len(m.switcherEntries) == 0 && m.switcherSelectionID == "" {
		return -1
	}
	for index := 0; index < m.switcherRowCount(); index++ {
		if m.switcherIndexID(index) == m.switcherSelectionID {
			return index
		}
	}
	return -1
}

// switcherSelectableRow 报告某一行是否可以选中。
func (m *model) switcherSelectableRow(index int) bool {
	if index < 0 || index >= m.switcherRowCount() {
		return false
	}
	if index == 0 {
		return true
	}
	return m.switcherSelectableEntry(m.switcherEntries[index-1])
}

// switcherSelectedIndex 返回选中会话在列表中的下标；选中"新建会话"或没有
// 选中项时返回 -1。
func (m *model) switcherSelectedIndex() int {
	if len(m.switcherEntries) == 0 {
		return -1
	}
	for index, entry := range m.switcherEntries {
		if entry.Session.ID == m.switcherSelectionID {
			return index
		}
	}
	return -1
}

// ensureSwitcherSelection 把选中项停在一个可切换的会话上。
//
// 没有可切换的会话时落到"新建会话"行，保证面板里永远有可执行的动作。
func (m *model) ensureSwitcherSelection() {
	if m.switcherSelectableRow(m.switcherSelectionIndex()) {
		return
	}
	for index := 1; index < m.switcherRowCount(); index++ {
		if m.switcherSelectableRow(index) {
			m.switcherSelectionID = m.switcherIndexID(index)
			return
		}
	}
	m.switcherSelectionID = switcherNewSessionID
}

// switcherSelectable 报告下标对应的会话是否可以切换。
func (m *model) switcherSelectable(index int) bool {
	if index < 0 || index >= len(m.switcherEntries) {
		return false
	}
	return m.switcherSelectableEntry(m.switcherEntries[index])
}

// switcherSelectableEntry 报告会话是否可以切换：当前会话只能看不能选。
func (m *model) switcherSelectableEntry(entry runtime.SessionEntry) bool {
	return entry.Session.ID != "" && entry.Session.ID != m.sessionID
}

// moveSwitcherSelection 在"新建会话"和可切换会话之间循环移动选中项。
func (m *model) moveSwitcherSelection(delta int) {
	total := m.switcherRowCount()
	if total == 0 || delta == 0 {
		return
	}
	start := m.switcherSelectionIndex()
	if start < 0 {
		start = 0
	}
	for step := 1; step <= total; step++ {
		index := ((start+delta*step)%total + total) % total
		if !m.switcherSelectableRow(index) {
			continue
		}
		m.switcherSelectionID = m.switcherIndexID(index)
		return
	}
}

// acceptSwitcherSelection 切换到选中的会话。
func (m *model) acceptSwitcherSelection() tea.Cmd {
	if m.switcherSwitching || m.switcherCreating {
		return nil
	}
	if m.switcherSelectionID == switcherNewSessionID {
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
	return m.switchSessionCommand(entry, resumeFromSwitcher)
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
	return m.closeSessionCommand(entry.Session.ID, sessionChoiceTitle(entry.Session))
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
	remaining := make([]runtime.SessionEntry, 0, len(m.switcherEntries))
	for _, entry := range m.switcherEntries {
		if entry.Session.ID == message.sessionID {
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
		seen[strings.TrimSpace(entry.Session.WorkingDir)] = struct{}{}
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
	newSessionLine := m.sessionChoiceLine(
		prefix,
		textSessionStatusBlank,
		textSwitcherNewSession,
		width,
		m.switcherSelectionID == switcherNewSessionID,
		false,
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
		if start > 0 && rows[start].header == "" && rows[start-1].header != "" {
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
		body := m.switcherEntryText(entry, width)
		lines = append(lines, m.sessionChoiceLine(
			prefix,
			m.switcherStatus(entry),
			body,
			width,
			row.index == selected,
			entry.Session.ID == m.sessionID,
		))
	}
	return append([]string{newSessionLine}, lines...)
}

// switcherLayoutRows 把会话列表展开成带目录标题的渲染行。
//
// 会话按更新时间倒序，同一目录的会话可能被别的目录隔开，因此先按目录归组
// 再展开：每个目录只出现一个标题，组的顺序取该目录最近一次出现的位置。
func (m *model) switcherLayoutRows() []switcherRow {
	order := make([]string, 0, 4)
	groups := make(map[string][]int, 4)
	for index, entry := range m.switcherEntries {
		directory := strings.TrimSpace(entry.Session.WorkingDir)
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
		}
	}
	return rows
}

// switcherStatus 渲染会话行首的运行状态格。
//
// 运行中的会话显示主题强调色的小点；空闲会话留白，不画占位符号。当前会话
// 同样留白，整行用更暗的样式表示只读。
func (m *model) switcherStatus(entry runtime.SessionEntry) string {
	if entry.Status != runtime.TurnRunning || entry.Session.ID == m.sessionID {
		return textSessionStatusBlank
	}
	return m.theme.running.Render(textSessionRunningMark)
}

// switcherEntryText 渲染会话标题和右对齐的状态、轮数与时间。
func (m *model) switcherEntryText(entry runtime.SessionEntry, width int) string {
	// 行首是选中光标、状态格和分隔空格共三格。
	available := max(1, width-3)
	title := sessionChoiceTitle(entry.Session)
	meta := switcherEntryMeta(
		entry.Session,
		m.sessionID,
		width >= switcherWideMetaWidth,
	)
	if meta == "" {
		return ansi.Truncate(title, available, "…")
	}
	gap := available - ansi.StringWidth(title) - ansi.StringWidth(meta)
	if gap < 2 {
		title = ansi.Truncate(
			title,
			max(1, available-ansi.StringWidth(meta)-2),
			"…",
		)
		gap = max(1, available-ansi.StringWidth(title)-ansi.StringWidth(meta))
	}
	return ansi.Truncate(
		title+strings.Repeat(" ", gap)+meta,
		available,
		"…",
	)
}

// switcherEntryMeta 组合会话行的状态标签、轮数和不含日期的更新时刻。
//
// 窄终端下省掉轮数，把宽度留给会话标题。
func switcherEntryMeta(
	session domain.Session,
	currentSessionID string,
	withTurnCount bool,
) string {
	tags := make([]string, 0, 4)
	if session.ID == currentSessionID {
		tags = append(tags, textSwitcherCurrent)
	}
	if withTurnCount && session.TurnCount > 0 {
		tags = append(tags, fmt.Sprintf(textSwitcherTurnCount, session.TurnCount))
	}
	updatedAt := session.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = session.CreatedAt
	}
	if !updatedAt.IsZero() {
		tags = append(tags, switcherTimeLabel(updatedAt, time.Now()))
	}
	return strings.Join(tags, " · ")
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

// holdSessionCommand 异步取得会话持有。
func (m *model) holdSessionCommand(sessionID string) tea.Cmd {
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil || sessionID == "" {
			return sessionHoldMessage{sessionID: sessionID, hold: true}
		}
		return sessionHoldMessage{
			sessionID: sessionID,
			hold:      true,
			err:       client.HoldSession(ctx, sessionID),
		}
	}
}

// releaseSessionCommand 异步释放会话持有。
func (m *model) releaseSessionCommand(sessionID string) tea.Cmd {
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil || sessionID == "" {
			return sessionHoldMessage{sessionID: sessionID}
		}
		return sessionHoldMessage{
			sessionID: sessionID,
			err:       client.ReleaseSession(ctx, sessionID),
		}
	}
}

// handleSessionHold 处理取得持有的结果：被别的进程占着时立刻锁住输入框。
func (m *model) handleSessionHold(message sessionHoldMessage) tea.Cmd {
	if !message.hold {
		if message.err != nil {
			slog.Warn(
				"tui release session hold failed",
				"session_id", message.sessionID,
				"error", message.err,
			)
		}
		return nil
	}
	if message.err == nil {
		return nil
	}
	if errors.Is(message.err, apperrors.ErrRuntimeSessionOccupied) {
		return m.loadOccupancyCommand()
	}
	slog.Warn(
		"tui hold session failed",
		"session_id", message.sessionID,
		"error", message.err,
	)
	return nil
}

// inputLocked 报告输入框是否因为会话被其他进程占用而封住。
func (m *model) inputLocked() bool {
	return m.occupancy.Held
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
		return occupancyLoadedMessage{occupancy: occupancy, err: err}
	}
}

// handleOccupancyLoaded 应用一次按需的占用检查结果。
//
// 占用状态只在打开会话时读取、以及用户主动请求时刷新，不做后台轮询；
// 对面释放后按一次 Ctrl+R 就能恢复输入并重新取得持有。
func (m *model) handleOccupancyLoaded(message occupancyLoadedMessage) tea.Cmd {
	if message.err != nil {
		slog.Warn(
			"tui session occupancy check failed",
			"session_id", m.sessionID,
			"error", message.err,
		)
		return nil
	}
	m.occupancy = message.occupancy
	if message.occupancy.Held {
		return nil
	}
	// 占用已经释放，顺手把这个会话的持有拿回来。
	return m.holdSessionCommand(m.sessionID)
}
