package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

const (
	// maxResumeSessions 是恢复会话选择器一次加载的会话数。
	maxResumeSessions = 30
	// maxVisibleSessionChoices 是恢复会话选择器同时显示的会话行数。
	maxVisibleSessionChoices = 8
	// maxVisibleCommandChoices 是斜杠菜单同时显示的命令行数。
	maxVisibleCommandChoices = 10
	// subagentRefreshInterval 是子代理列表刷新运行状态的间隔。
	subagentRefreshInterval = time.Second
)

// slashMenuMode 标识输入框斜杠命令系统的当前状态。
type slashMenuMode int

const (
	// slashMenuHidden 表示没有显示斜杠菜单。
	slashMenuHidden slashMenuMode = iota
	// slashMenuCommands 表示正在选择斜杠命令。
	slashMenuCommands
	// slashMenuSessionsLoading 表示正在加载历史会话。
	slashMenuSessionsLoading
	// slashMenuSessions 表示正在选择要恢复的历史会话。
	slashMenuSessions
	// slashMenuResuming 表示正在恢复选中的历史会话。
	slashMenuResuming
	// slashMenuSubagentsLoading 表示正在加载当前会话的子代理会话。
	slashMenuSubagentsLoading
	// slashMenuSubagents 表示正在查看当前会话的子代理会话。
	slashMenuSubagents
)

// slashCommandGroup 是斜杠菜单中的命令分组。
type slashCommandGroup int

const (
	// slashGroupSystem 是会话、压缩和进程等系统命令。
	slashGroupSystem slashCommandGroup = iota
	// slashGroupSkill 是由 Agent Skills 提供的技能。
	slashGroupSkill
)

// slashCommand 是输入框可执行的斜杠命令。
type slashCommand struct {
	// name 是命令名称，不包含开头的斜杠。
	name string
	// description 是命令菜单中的中文说明。
	description string
	// group 决定菜单中的分组归属。
	group slashCommandGroup
	// allowRunning 表示轮次运行中仍可执行该命令；默认值 false 表示运行中禁用。
	allowRunning bool
	// busyNotice 是轮次运行中执行该命令时的提示文案。
	busyNotice string
}

// defaultSlashCommands 返回当前支持的斜杠命令。
//
// 切换会话的命令会在轮次运行中禁用，避免打断正在执行的步骤；退出进程不切换
// 会话，显式输入即执行，与 ctrl+c 的行为保持一致。
func defaultSlashCommands() []slashCommand {
	return []slashCommand{
		{
			name:        "clear",
			description: textSlashCommandClear,
			group:       slashGroupSystem,
			busyNotice:  textSlashClearBusy,
		},
		{
			name:        "compact",
			description: textSlashCommandCompact,
			group:       slashGroupSystem,
			busyNotice:  textSlashCompactBusy,
		},
		{
			name:        "resume",
			description: textSlashCommandResume,
			group:       slashGroupSystem,
			busyNotice:  textSlashBusy,
		},
		{
			name:         "subagent",
			description:  textSlashCommandSubagent,
			group:        slashGroupSystem,
			allowRunning: true,
		},
		{
			name:         "exit",
			description:  textSlashCommandExit,
			group:        slashGroupSystem,
			allowRunning: true,
		},
	}
}

// slashCommandReady 报告命令在当前界面状态下是否可以执行。
//
// 轮次运行中或正在启动时只放行声明了 allowRunning 的命令，避免切换会话或
// 重复启动轮次打断当前执行。
func (m *model) slashCommandReady(command slashCommand) bool {
	if command.allowRunning {
		return true
	}
	return !m.running && !m.starting
}

// hasRunnableSlashCommand 报告候选命令中是否存在当前可执行的命令。
func (m *model) hasRunnableSlashCommand(matches []slashCommand) bool {
	for _, command := range matches {
		if m.slashCommandReady(command) {
			return true
		}
	}
	return false
}

// alignSlashSelection 把选中项停到可执行的命令上。
//
// 没有可执行命令时保留当前下标，回车仍会给出运行中不可用的提示。
func (m *model) alignSlashSelection(matches []slashCommand) {
	if len(matches) == 0 {
		m.slashSelection = 0
		return
	}
	m.slashSelection = min(max(0, m.slashSelection), len(matches)-1)
	if m.slashCommandReady(matches[m.slashSelection]) {
		return
	}
	for index, command := range matches {
		if m.slashCommandReady(command) {
			m.slashSelection = index
			return
		}
	}
}

// syncSlashMenu 根据输入框内容更新命令菜单的候选和显隐状态。
func (m *model) syncSlashMenu() {
	switch m.slashMode {
	case slashMenuHidden, slashMenuCommands:
	default:
		return
	}

	matches := m.matchingSlashCommands()
	if len(matches) == 0 {
		m.slashMode = slashMenuHidden
		m.slashSelection = 0
		return
	}
	m.slashMode = slashMenuCommands
	m.helpVisible = false
	m.alignSlashSelection(matches)
}

// matchingSlashCommands 返回输入内容匹配的斜杠命令。
//
// 系统命令按前缀匹配，技能按子串匹配：技能名常带项目前缀（如
// egent-npm-release），只键入 release 也要能找到它。
func (m *model) matchingSlashCommands() []slashCommand {
	value := m.composer.Value()
	if !strings.HasPrefix(value, "/") ||
		strings.ContainsAny(value, "\r\n \t") {
		return nil
	}
	query := strings.ToLower(strings.TrimPrefix(value, "/"))
	matches := make([]slashCommand, 0, len(m.slashCommands)+len(m.skillChoices))
	for _, command := range m.slashCommands {
		if strings.HasPrefix(strings.ToLower(command.name), query) {
			matches = append(matches, command)
		}
	}
	for _, command := range m.skillSlashCommands() {
		if strings.Contains(strings.ToLower(command.name), query) {
			matches = append(matches, command)
		}
	}
	return matches
}

// skillSlashCommands 把已发现的技能转换成菜单中的斜杠命令。
//
// 技能只是把正文注入下一轮输入，不依赖轮次状态，因此运行中依然可选。
func (m *model) skillSlashCommands() []slashCommand {
	commands := make([]slashCommand, 0, len(m.skillChoices))
	for _, skill := range m.skillChoices {
		commands = append(commands, slashCommand{
			name:         skill.Name,
			description:  oneLine(skill.Description),
			group:        slashGroupSkill,
			allowRunning: true,
		})
	}
	return commands
}

// slashMenuVisible 报告是否需要拦截回车和上下键。
func (m *model) slashMenuVisible() bool {
	switch m.slashMode {
	case slashMenuCommands, slashMenuSessionsLoading,
		slashMenuSessions, slashMenuResuming,
		slashMenuSubagentsLoading, slashMenuSubagents:
		return true
	default:
		return false
	}
}

// moveSlashSelection 在斜杠命令或会话列表中移动选中项。
func (m *model) moveSlashSelection(delta int) bool {
	switch m.slashMode {
	case slashMenuCommands:
		matches := m.matchingSlashCommands()
		if len(matches) == 0 {
			return true
		}
		selection := m.slashSelection
		for step := 0; step < len(matches); step++ {
			selection = wrapSelection(selection, delta, len(matches))
			if m.slashCommandReady(matches[selection]) {
				m.slashSelection = selection
				break
			}
		}
		return true
	case slashMenuSessions, slashMenuSubagents:
		if len(m.sessionChoices) == 0 {
			return true
		}
		m.sessionSelection = wrapSelection(
			m.sessionSelection,
			delta,
			len(m.sessionChoices),
		)
		return true
	case slashMenuSessionsLoading, slashMenuResuming, slashMenuSubagentsLoading:
		return true
	default:
		return false
	}
}

// completeSlashSelection 把当前选中的斜杠命令补全到输入框。
func (m *model) completeSlashSelection() bool {
	if m.slashMode != slashMenuCommands {
		return false
	}
	matches := m.matchingSlashCommands()
	if len(matches) == 0 {
		return false
	}
	m.setComposerValue("/" + matches[m.slashSelection].name)
	m.syncSlashMenu()
	return true
}

// wrapSelection 在给定范围内循环移动选中项。
func wrapSelection(current int, delta int, length int) int {
	if length <= 0 {
		return 0
	}
	current = (current + delta) % length
	if current < 0 {
		current += length
	}
	return current
}

// cancelSlashMenu 关闭当前菜单；从会话选择器返回命令菜单。
func (m *model) cancelSlashMenu() {
	switch m.slashMode {
	case slashMenuSessions, slashMenuSessionsLoading:
		m.slashMode = slashMenuCommands
		m.sessionChoices = nil
		m.sessionSelection = 0
		m.sessionError = nil
		m.setComposerValue("/resume")
	case slashMenuSubagents, slashMenuSubagentsLoading:
		m.slashMode = slashMenuCommands
		m.sessionChoices = nil
		m.sessionSelection = 0
		m.sessionError = nil
		m.setComposerValue("/subagent")
	case slashMenuCommands:
		m.closeSlashMenu(true)
	}
}

// closeSlashMenu 关闭斜杠菜单并按需清空输入框。
func (m *model) closeSlashMenu(clearInput bool) {
	m.slashMode = slashMenuHidden
	m.slashSelection = 0
	m.sessionChoices = nil
	m.sessionSelection = 0
	m.sessionError = nil
	m.sessionStatuses = nil
	if clearInput {
		m.composer.Reset()
		m.resetInputHistoryNavigation()
	}
}

// setComposerValue 设置输入框内容并把光标移到末尾。
func (m *model) setComposerValue(value string) {
	m.composer.SetValue(value)
	m.composer.CursorEnd()
	m.resetInputHistoryNavigation()
	m.scrollTranscriptToBottom()
}

// acceptSlashSelection 执行当前选中的斜杠命令或恢复会话。
func (m *model) acceptSlashSelection() tea.Cmd {
	switch m.slashMode {
	case slashMenuCommands:
		matches := m.matchingSlashCommands()
		if len(matches) == 0 {
			return nil
		}
		command := matches[m.slashSelection]
		if !m.slashCommandReady(command) {
			m.closeSlashMenu(true)
			if command.busyNotice != "" {
				m.addNotice(
					command.busyNotice,
					"slash:"+command.name+"-busy",
				)
			}
			m.scrollTranscriptToBottom()
			return nil
		}
		if command.group == slashGroupSkill {
			m.insertSkillCommand(command.name)
			return nil
		}
		switch command.name {
		case "clear":
			m.startNewSession()
		case "compact":
			m.closeSlashMenu(true)
			m.scrollTranscriptToBottom()
			return m.compactCommand()
		case "resume":
			m.slashMode = slashMenuSessionsLoading
			m.sessionChoices = nil
			m.sessionSelection = 0
			m.sessionError = nil
			m.composer.Reset()
			m.scrollTranscriptToBottom()
			return m.loadSessionsCommand()
		case "subagent":
			m.slashMode = slashMenuSubagentsLoading
			m.sessionChoices = nil
			m.sessionSelection = 0
			m.sessionError = nil
			m.composer.Reset()
			m.scrollTranscriptToBottom()
			return m.loadSubagentTreeCommand()
		case "exit":
			return tea.Quit
		default:
			m.closeSlashMenu(true)
		}
	case slashMenuSessions:
		if len(m.sessionChoices) == 0 {
			return nil
		}
		session := m.sessionChoices[m.sessionSelection]
		m.resumeOrigin = slashMenuSessions
		m.slashMode = slashMenuResuming
		m.sessionError = nil
		m.scrollTranscriptToBottom()
		return m.resumeSessionCommand(session.ID)
	case slashMenuSubagents:
		if len(m.sessionChoices) == 0 {
			return nil
		}
		session := m.sessionChoices[m.sessionSelection]
		m.resumeOrigin = slashMenuSubagents
		m.slashMode = slashMenuResuming
		m.sessionError = nil
		m.scrollTranscriptToBottom()
		return m.resumeSessionCommand(session.ID)
	}
	return nil
}

// insertSkillCommand 把选中的技能以 /name 形式填入输入框。
//
// 只做补全不直接提交，用户可以继续补充任务描述再发送。
func (m *model) insertSkillCommand(name string) {
	m.setComposerValue("/" + name + " ")
	m.closeSlashMenu(false)
}

// startNewSession 关闭当前会话，回到等待懒创建的新会话状态。
//
// 新会话不在此时调用 Runtime，仍在下次提交时创建；关闭旧订阅并递增
// 订阅代次，让切换前排队的旧事件被丢弃。
func (m *model) startNewSession() {
	if m.subscription != nil {
		m.subscription.Close()
	}
	m.subscription = nil
	m.events = nil
	m.eventGeneration++
	m.sessionID = ""
	m.sessionTitle = textNewSession
	m.agentType = m.defaultAgentType
	m.sessionReady = false
	m.sessionClosed = false
	m.running = false
	m.starting = false
	m.activeTurnID = ""
	m.lastTurnID = ""
	m.startedAt = time.Time{}
	m.completedElapsed = 0
	m.queuedCount = 0
	m.contextUsedTokens = 0
	m.helpVisible = false
	m.selection = textSelection{}
	m.sessionStatuses = nil
	m.inputHistory = nil
	m.pendingImages = nil
	m.imageTasks = 0
	m.imageGeneration++
	m.resetInputHistoryNavigation()
	m.resetReasoning()
	// 清空 transcript 后回到欢迎页，和刚启动时的空白界面保持一致。
	m.restoreHistory(nil)
	m.closeSlashMenu(true)
	m.scrollTranscriptToBottom()
}

// compactCommand 异步压缩当前会话的上下文。
//
// 压缩是一次独立的摘要模型调用，不启动轮次；结果用同一条提示原地替换
// “正在压缩”，避免在 transcript 里堆叠多条状态行。
func (m *model) compactCommand() tea.Cmd {
	sessionID := m.sessionID
	if sessionID == "" {
		m.addNotice(textSlashCompactNoHistory, "notice:compact")
		m.scrollTranscriptToBottom()
		return nil
	}
	client := m.client
	ctx := m.ctx
	if client == nil {
		m.addNotice(
			fmt.Sprintf(textSlashCompactFailed, "客户端不可用"),
			"notice:compact",
		)
		m.scrollTranscriptToBottom()
		return nil
	}
	if m.compacting {
		m.addNotice(textCompactingNotice, "notice:compact")
		m.scrollTranscriptToBottom()
		return nil
	}
	m.compacting = true
	m.addNotice(textSlashCompactRunning, "notice:compact")
	m.scrollTranscriptToBottom()
	return func() tea.Msg {
		compaction, err := client.CompactSession(ctx, sessionID)
		return compactionDoneMessage{compaction: compaction, err: err}
	}
}

// handleCompactionDone 把主动压缩结果渲染成系统提示。
func (m *model) handleCompactionDone(message compactionDoneMessage) {
	m.compacting = false
	switch {
	case message.err != nil:
		m.addNotice(
			fmt.Sprintf(textSlashCompactFailed, message.err),
			"notice:compact",
		)
	case message.compaction == nil:
		m.addNotice(textSlashCompactNoHistory, "notice:compact")
	default:
		m.addNotice(
			fmt.Sprintf(
				textSlashCompactDone,
				len(message.compaction.ShadowedMessageIDs),
				message.compaction.BeforeTokens,
				message.compaction.AfterTokens,
			),
			"notice:compact",
		)
	}
	m.scrollTranscriptToBottom()
}

// loadSessionsCommand 异步加载最近更新的历史会话。
func (m *model) loadSessionsCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return sessionsLoadedMessage{err: fmt.Errorf("tui: client is nil")}
		}
		sessions, err := client.ListSessions(ctx, maxResumeSessions)
		return sessionsLoadedMessage{sessions: sessions, err: err}
	}
}

// loadSubagentTreeCommand 异步加载当前会话所在的主/子代理会话树。
func (m *model) loadSubagentTreeCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	sessionID := m.sessionID
	return func() tea.Msg {
		if client == nil {
			return sessionsLoadedMessage{
				tree: true,
				err:  fmt.Errorf("tui: client is nil"),
			}
		}
		if sessionID == "" {
			return sessionsLoadedMessage{tree: true}
		}
		entries, err := client.SessionTree(ctx, sessionID)
		return sessionsLoadedMessage{entries: entries, tree: true, err: err}
	}
}

// subagentRefreshTick 安排下一次子代理列表状态刷新。
func subagentRefreshTick() tea.Cmd {
	return tea.Tick(subagentRefreshInterval, func(time.Time) tea.Msg {
		return subagentRefreshMessage{}
	})
}

// subagentMenuVisible 报告子代理菜单是否仍处于可刷新状态。
func (m *model) subagentMenuVisible() bool {
	return m.slashMode == slashMenuSubagents ||
		m.slashMode == slashMenuSubagentsLoading
}

// resumeSessionCommand 异步加载历史消息并订阅选中的会话。
func (m *model) resumeSessionCommand(sessionID string) tea.Cmd {
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return sessionResumedMessage{err: fmt.Errorf("tui: client is nil")}
		}
		subscription, err := client.SubscribeSession(ctx, sessionID)
		if err != nil {
			return sessionResumedMessage{
				err: fmt.Errorf("subscribe session: %w", err),
			}
		}
		snapshot, err := client.LoadSession(ctx, sessionID)
		if err != nil {
			subscription.Close()
			return sessionResumedMessage{
				err: fmt.Errorf("load session: %w", err),
			}
		}
		return sessionResumedMessage{
			snapshot:     snapshot,
			subscription: subscription,
		}
	}
}

// handleSessionsLoaded 把异步加载结果应用到恢复会话选择器。
func (m *model) handleSessionsLoaded(message sessionsLoadedMessage) {
	switch m.slashMode {
	case slashMenuSessionsLoading:
		if message.tree {
			return
		}
		m.slashMode = slashMenuSessions
	case slashMenuSubagentsLoading:
		if !message.tree {
			return
		}
		m.slashMode = slashMenuSubagents
		m.scrollTranscriptToBottom()
	case slashMenuSessions:
		if message.tree {
			return
		}
	case slashMenuSubagents:
		if !message.tree {
			return
		}
	default:
		return
	}
	m.sessionError = message.err
	if message.tree {
		m.handleSubagentTree(message.entries)
		return
	}

	m.sessionChoices = nil
	m.sessionSelection = 0
	if message.err != nil {
		return
	}
	for _, session := range message.sessions {
		if session.TurnCount == 0 {
			continue
		}
		// 恢复列表排除当前会话和子 Agent 会话。
		if session.ID == m.sessionID || session.ParentSessionID != "" {
			continue
		}
		m.sessionChoices = append(m.sessionChoices, session)
	}
	m.scrollTranscriptToBottom()
}

// handleSubagentTree 用会话树和运行状态刷新子代理选择器。
func (m *model) handleSubagentTree(entries []runtime.SessionEntry) {
	m.sessionChoices = make([]domain.Session, 0, len(entries))
	m.sessionStatuses = make(map[string]runtime.TurnStatus, len(entries))
	for _, entry := range entries {
		m.sessionChoices = append(m.sessionChoices, entry.Session)
		m.sessionStatuses[entry.Session.ID] = entry.Status
	}
	if len(m.sessionChoices) == 0 {
		m.sessionSelection = 0
	} else {
		m.sessionSelection = min(
			max(0, m.sessionSelection),
			len(m.sessionChoices)-1,
		)
	}
}

// handleSessionResumed 切换当前会话、重绘历史并启动新订阅等待。
func (m *model) handleSessionResumed(message sessionResumedMessage) tea.Cmd {
	if message.err != nil {
		m.slashMode = m.resumeOrigin
		if m.slashMode != slashMenuSubagents {
			m.slashMode = slashMenuSessions
		}
		m.sessionError = message.err
		m.scrollTranscriptToBottom()
		return nil
	}

	oldSubscription := m.subscription
	m.subscription = message.subscription
	m.events = message.subscription.Events()
	if oldSubscription != nil {
		oldSubscription.Close()
	}
	m.eventGeneration++
	m.sessionID = message.snapshot.Session.ID
	m.sessionTitle = message.snapshot.Session.Title
	if workingDir := message.snapshot.Session.WorkingDir; workingDir != "" {
		m.workingDirectory = workingDir
		m.gitBranch = detectGitBranch(m.ctx, workingDir)
	}
	if message.snapshot.Session.AgentType != "" {
		m.agentType = message.snapshot.Session.AgentType
	}
	m.sessionReady = true
	m.sessionClosed = false
	m.running = false
	m.starting = false
	m.activeTurnID = ""
	m.lastTurnID = ""
	m.startedAt = time.Time{}
	m.completedElapsed = 0
	m.queuedCount = 0
	m.contextUsedTokens = 0
	m.helpVisible = false
	m.selection = textSelection{}
	m.sessionStatuses = nil
	m.inputHistory = nil
	m.pendingImages = nil
	m.imageTasks = 0
	m.imageGeneration++
	m.resetInputHistoryNavigation()
	m.resetReasoning()
	m.closeSlashMenu(true)
	m.restoreHistory(message.snapshot.Messages)
	m.scrollTranscriptToBottom()
	return waitForSessionEvents(m.events, m.eventGeneration)
}

// slashMenuView 渲染输入框上方的斜杠命令或会话选择器。
func (m *model) slashMenuView(width int) string {
	if !m.slashMenuVisible() {
		return ""
	}
	width = max(1, width)
	indent, _, contentWidth := composerLayout(width)
	prefix := strings.Repeat(" ", indent+2)
	prefixWidth := min(ansi.StringWidth(prefix), max(0, width-1))
	prefix = strings.Repeat(" ", prefixWidth)
	menuWidth := max(1, min(contentWidth, width-prefixWidth))
	lines := make([]string, 0, maxVisibleSessionChoices+3)
	switch m.slashMode {
	case slashMenuCommands:
		matches := m.matchingSlashCommands()
		runnable := m.hasRunnableSlashCommand(matches)
		start, end := commandChoiceWindow(m.slashSelection, len(matches))
		previousGroup := slashCommandGroup(-1)
		for index := start; index < end; index++ {
			command := matches[index]
			if index == start || command.group != previousGroup {
				lines = append(lines, prefix+m.theme.tool.Render(
					ansi.Truncate(
						slashCommandGroupTitle(command.group),
						menuWidth,
						"…",
					),
				))
				previousGroup = command.group
			}
			ready := m.slashCommandReady(command)
			line := "  /" + command.name + "  " + command.description
			if !ready {
				line += " " + textSlashCommandBusySuffix
			}
			if ready && index == m.slashSelection {
				line = "› /" + command.name + "  " + command.description
				lines = append(
					lines,
					m.slashSelectedLine(prefix, line, menuWidth),
				)
				continue
			}
			line = ansi.Truncate(line, menuWidth, "…")
			if !ready {
				lines = append(lines, prefix+m.theme.faint.Render(line))
				continue
			}
			lines = append(lines, prefix+m.theme.muted.Render(line))
		}
		hint := textSlashCommandsHint
		if !runnable {
			hint = textSlashCommandsBusyHint
		}
		lines = append(lines, prefix+m.theme.faint.Render(
			ansi.Truncate(hint, menuWidth, "…"),
		))
	case slashMenuSessionsLoading:
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(textSlashSessionsLoading, menuWidth, "…"),
		))
	case slashMenuSubagentsLoading:
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(textSlashSubagentsLoading, menuWidth, "…"),
		))
	case slashMenuResuming:
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(textSlashSessionResuming, menuWidth, "…"),
		))
	case slashMenuSessions:
		lines = append(lines, prefix+m.theme.tool.Render(
			ansi.Truncate(textSlashResumeTitle, menuWidth, "…"),
		))
		if m.sessionError != nil {
			lines = append(lines, prefix+m.theme.error.Render(
				ansi.Truncate(m.sessionError.Error(), menuWidth, "…"),
			))
		}
		if len(m.sessionChoices) == 0 && m.sessionError == nil {
			lines = append(lines, prefix+m.theme.faint.Render(
				ansi.Truncate(textSlashNoSessions, menuWidth, "…"),
			))
		}
		if len(m.sessionChoices) > 0 {
			start, end := sessionChoiceWindow(
				m.sessionSelection,
				len(m.sessionChoices),
			)
			for index := start; index < end; index++ {
				session := m.sessionChoices[index]
				line := "  " + sessionChoiceTitle(session) + "  " +
					sessionChoiceMeta(session)
				if index == m.sessionSelection {
					line = "› " + sessionChoiceTitle(session) + "  " +
						sessionChoiceMeta(session)
					lines = append(
						lines,
						m.slashSelectedLine(prefix, line, menuWidth),
					)
					continue
				}
				line = ansi.Truncate(line, menuWidth, "…")
				lines = append(lines, prefix+m.theme.muted.Render(line))
			}
		}
		lines = append(lines, prefix+m.theme.faint.Render(
			ansi.Truncate(textSlashSessionsHint, menuWidth, "…"),
		))
	case slashMenuSubagents:
		lines = append(lines, prefix+m.theme.tool.Render(
			ansi.Truncate(textSlashSubagentTitle, menuWidth, "…"),
		))
		if m.sessionError != nil {
			lines = append(lines, prefix+m.theme.error.Render(
				ansi.Truncate(m.sessionError.Error(), menuWidth, "…"),
			))
		}
		if len(m.sessionChoices) == 0 && m.sessionError == nil {
			lines = append(lines, prefix+m.theme.faint.Render(
				ansi.Truncate(textSlashNoSubagents, menuWidth, "…"),
			))
		}
		if len(m.sessionChoices) > 0 {
			start, end := sessionChoiceWindow(
				m.sessionSelection,
				len(m.sessionChoices),
			)
			for index := start; index < end; index++ {
				session := m.sessionChoices[index]
				status := m.sessionStatuses[session.ID]
				dot := m.theme.faint.Render("○")
				if status == runtime.TurnRunning {
					dot = m.theme.success.Render("●")
				}
				body := subagentChoiceText(session, status, m.sessionID)
				lines = append(
					lines,
					m.subagentChoiceLine(
						prefix,
						dot,
						body,
						menuWidth,
						index == m.sessionSelection,
					),
				)
			}
		}
		lines = append(lines, prefix+m.theme.faint.Render(
			ansi.Truncate(textSlashSubagentsHint, menuWidth, "…"),
		))
	}
	return strings.Join(lines, "\n")
}

// slashSelectedLine 渲染铺满菜单内容宽度的整行选中项。
func (m *model) slashSelectedLine(prefix string, text string, width int) string {
	width = max(1, width)
	text = ansi.Truncate(text, width, "…")
	const marker = "› "
	if strings.HasPrefix(text, marker) {
		body := strings.TrimPrefix(text, marker)
		bodyWidth := max(0, width-ansi.StringWidth(marker))
		if padding := bodyWidth - ansi.StringWidth(body); padding > 0 {
			body += strings.Repeat(" ", padding)
		}
		return prefix +
			m.theme.menuSelectedMarker.Render(marker) +
			m.theme.menuSelected.Render(body)
	}
	if padding := width - ansi.StringWidth(text); padding > 0 {
		text += strings.Repeat(" ", padding)
	}
	return prefix + m.theme.menuSelected.Render(text)
}

// subagentChoiceLine 渲染带运行状态圆点的子代理会话行。
func (m *model) subagentChoiceLine(
	prefix string,
	dot string,
	body string,
	width int,
	selected bool,
) string {
	width = max(1, width)
	const marker = "› "
	const markerWidth = 2
	bodyWidth := max(1, width-markerWidth-2)
	body = ansi.Truncate(body, bodyWidth, "…")
	if selected {
		if padding := bodyWidth - ansi.StringWidth(body); padding > 0 {
			body += strings.Repeat(" ", padding)
		}
		return prefix +
			m.theme.menuSelectedMarker.Render(marker) +
			dot + " " +
			m.theme.menuSelected.Render(body)
	}
	return prefix + "  " + dot + " " + m.theme.muted.Render(body)
}

// subagentChoiceText 返回子代理会话行中除去圆点的说明文字。
func subagentChoiceText(
	session domain.Session,
	status runtime.TurnStatus,
	currentSessionID string,
) string {
	body := sessionChoiceTitle(session)
	tags := make([]string, 0, 4)
	if session.AgentType == domain.AgentTypeMain {
		tags = append(tags, textSlashSubagentMain)
	} else {
		tags = append(tags, textSlashSubagentChild)
	}
	if status == runtime.TurnRunning {
		tags = append(tags, textSlashSubagentRunning)
	}
	if session.ID == currentSessionID {
		tags = append(tags, textSlashSubagentCurrent)
	}
	if session.TurnCount > 0 {
		tags = append(tags, fmt.Sprintf("%d轮", session.TurnCount))
	}
	return body + "  " + strings.Join(tags, " · ")
}

// sessionChoiceWindow 返回会话选择器需要渲染的窗口范围。
func sessionChoiceWindow(selected int, total int) (int, int) {
	return choiceWindow(selected, total, maxVisibleSessionChoices)
}

// commandChoiceWindow 返回斜杠命令菜单需要渲染的窗口范围。
func commandChoiceWindow(selected int, total int) (int, int) {
	return choiceWindow(selected, total, maxVisibleCommandChoices)
}

// choiceWindow 把选中项保持在可见范围内。
func choiceWindow(selected int, total int, visible int) (int, int) {
	if total <= 0 {
		return 0, 0
	}
	if visible <= 0 || total <= visible {
		return 0, total
	}
	start := selected - visible/2
	if start < 0 {
		start = 0
	}
	if start+visible > total {
		start = total - visible
	}
	return start, start + visible
}

// slashCommandGroupTitle 返回命令分组在菜单中的标题文字。
func slashCommandGroupTitle(group slashCommandGroup) string {
	switch group {
	case slashGroupSkill:
		return textSlashGroupSkill
	default:
		return textSlashGroupSystem
	}
}

// sessionChoiceTitle 返回会话选择器展示的标题。
func sessionChoiceTitle(session domain.Session) string {
	title := oneLine(session.Title)
	if title == "" {
		return textNewSession
	}
	return title
}

// sessionChoiceMeta 返回会话选择器展示的时间和短标识。
func sessionChoiceMeta(session domain.Session) string {
	updatedAt := session.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = session.CreatedAt
	}
	meta := shortSessionID(session.ID)
	if !updatedAt.IsZero() {
		meta = updatedAt.Format("01-02 15:04") + " · " + meta
	}
	if session.TurnCount > 0 {
		meta += fmt.Sprintf(" · %d轮", session.TurnCount)
	}
	return meta
}

// shortSessionID 返回便于在窄终端辨认的会话短标识。
func shortSessionID(sessionID string) string {
	const visible = 8
	if len(sessionID) <= visible {
		return sessionID
	}
	return "…" + sessionID[len(sessionID)-visible:]
}
