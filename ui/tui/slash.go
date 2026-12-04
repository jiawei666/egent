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
	// maxVisibleSessionChoices 是子代理会话列表同时显示的会话行数。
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
	// slashMenuResuming 表示正在切换到选中的会话。
	slashMenuResuming
	// slashMenuSubagentsLoading 表示正在加载当前会话的子代理会话。
	slashMenuSubagentsLoading
	// slashMenuSubagents 表示正在查看当前会话的子代理会话。
	slashMenuSubagents
	// slashMenuModels 表示正在选择运行模型。
	slashMenuModels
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
			name:         "model",
			description:  textSlashCommandModel,
			group:        slashGroupSystem,
			allowRunning: true,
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
	case slashMenuCommands, slashMenuResuming,
		slashMenuSubagentsLoading, slashMenuSubagents, slashMenuModels:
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
	case slashMenuSubagents:
		if len(m.sessionChoices) == 0 {
			return true
		}
		m.sessionSelection = wrapSelection(
			m.sessionSelection,
			delta,
			len(m.sessionChoices),
		)
		return true
	case slashMenuModels:
		if len(m.modelChoices) == 0 {
			return true
		}
		m.modelSelection = wrapSelection(
			m.modelSelection,
			delta,
			len(m.modelChoices),
		)
		return true
	case slashMenuResuming, slashMenuSubagentsLoading:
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

// closeSlashMenu 关闭斜杠菜单并按需清空输入框。
func (m *model) closeSlashMenu(clearInput bool) {
	m.slashMode = slashMenuHidden
	m.slashSelection = 0
	m.sessionChoices = nil
	m.sessionSelection = 0
	m.sessionError = nil
	m.modelChoices = nil
	m.modelSelection = 0
	m.modelError = nil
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
			return m.startNewSession()
		case "compact":
			m.closeSlashMenu(true)
			m.scrollTranscriptToBottom()
			return m.compactCommand()
		case "subagent":
			m.slashMode = slashMenuSubagentsLoading
			m.sessionChoices = nil
			m.sessionSelection = 0
			m.sessionError = nil
			m.composer.Reset()
			m.scrollTranscriptToBottom()
			return m.loadSubagentTreeCommand()
		case "model":
			return m.openModelMenu()
		case "exit":
			return tea.Quit
		default:
			m.closeSlashMenu(true)
		}
	case slashMenuSubagents:
		if len(m.sessionChoices) == 0 {
			return nil
		}
		entry := m.sessionChoices[m.sessionSelection]
		m.slashMode = slashMenuResuming
		m.sessionError = nil
		m.scrollTranscriptToBottom()
		return m.switchSessionCommand(entry, resumeFromSubagent)
	case slashMenuModels:
		return m.acceptModelSelection()
	}
	return nil
}

// openModelMenu 打开模型选择面板。
//
// 只在应用层提供模型列表时可用；没有列表说明本次启动没能拉取到提供商
// 模型，提示用户改用环境变量指定。
func (m *model) openModelMenu() tea.Cmd {
	m.composer.Reset()
	if m.modelSwitcher == nil {
		m.closeSlashMenu(true)
		m.addNotice(textSlashModelUnavailable, "slash:model")
		m.scrollTranscriptToBottom()
		return nil
	}
	choices := m.modelSwitcher.Models()
	if len(choices) == 0 {
		m.closeSlashMenu(true)
		m.addNotice(textSlashModelNoChoices, "slash:model")
		m.scrollTranscriptToBottom()
		return nil
	}

	m.slashMode = slashMenuModels
	m.modelChoices = choices
	m.modelSelection = 0
	m.modelError = nil
	current := m.modelSwitcher.CurrentModel()
	for index, name := range choices {
		if name == current {
			m.modelSelection = index
			break
		}
	}
	m.scrollTranscriptToBottom()
	return nil
}

// acceptModelSelection 切换当前选中的模型并刷新底部栏。
//
// 切换立即生效于下一轮；当前轮次已经在跑时提示“下一轮生效”，避免让人
// 以为正在输出的内容会中途换模型。
func (m *model) acceptModelSelection() tea.Cmd {
	if len(m.modelChoices) == 0 || m.modelSwitcher == nil {
		return nil
	}
	name := m.modelChoices[m.modelSelection]
	if err := m.modelSwitcher.SetModel(name); err != nil {
		m.modelError = err
		m.scrollTranscriptToBottom()
		return nil
	}

	running := m.running || m.starting
	m.modelName = m.modelSwitcher.CurrentModel()
	m.contextWindow = m.modelSwitcher.CurrentContextWindow()
	m.closeSlashMenu(true)
	notice := fmt.Sprintf(textSlashModelSwitched, m.modelName)
	if running {
		notice = fmt.Sprintf(textSlashModelSwitchedNextTurn, m.modelName)
	}
	m.addNotice(notice, "slash:model")
	m.scrollTranscriptToBottom()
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
func (m *model) startNewSession() tea.Cmd {
	previousSessionID := m.sessionID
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
	m.occupancy = runtime.SessionOccupancy{}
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
	if previousSessionID == "" {
		return nil
	}
	return m.releaseSessionCommand(previousSessionID)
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
			fmt.Sprintf(textSlashCompactFailed, "client unavailable"),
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

// loadSubagentTreeCommand 异步加载当前会话所在的主/子代理会话树。
func (m *model) loadSubagentTreeCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	sessionID := m.sessionID
	return func() tea.Msg {
		if client == nil {
			return subagentsLoadedMessage{err: fmt.Errorf("tui: client is nil")}
		}
		if sessionID == "" {
			return subagentsLoadedMessage{}
		}
		entries, err := client.SessionTree(ctx, sessionID)
		return subagentsLoadedMessage{entries: entries, err: err}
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

// switchSessionCommand 异步加载历史消息并订阅要切换到的会话。
func (m *model) switchSessionCommand(
	entry runtime.SessionEntry,
	target resumeTarget,
) tea.Cmd {
	client := m.client
	ctx := m.ctx
	sessionID := entry.Session.ID
	return func() tea.Msg {
		if client == nil {
			return sessionResumedMessage{
				target: target,
				err:    fmt.Errorf("tui: client is nil"),
			}
		}
		subscription, err := client.SubscribeSession(ctx, sessionID)
		if err != nil {
			return sessionResumedMessage{
				target: target,
				err:    fmt.Errorf("subscribe session: %w", err),
			}
		}
		snapshot, err := client.LoadSession(ctx, sessionID)
		if err != nil {
			subscription.Close()
			return sessionResumedMessage{
				target: target,
				err:    fmt.Errorf("load session: %w", err),
			}
		}
		return sessionResumedMessage{
			snapshot:     snapshot,
			subscription: subscription,
			entry:        entry,
			target:       target,
		}
	}
}

// handleSubagentsLoaded 把异步加载结果应用到子代理会话列表。
func (m *model) handleSubagentsLoaded(message subagentsLoadedMessage) {
	switch m.slashMode {
	case slashMenuSubagentsLoading:
		m.slashMode = slashMenuSubagents
		m.scrollTranscriptToBottom()
	case slashMenuSubagents:
	default:
		return
	}
	m.sessionError = message.err
	if message.err != nil {
		return
	}
	m.handleSubagentTree(message.entries)
}

// handleSubagentTree 用会话树和运行状态刷新子代理选择器。
func (m *model) handleSubagentTree(entries []runtime.SessionEntry) {
	m.sessionChoices = entries
	if len(m.sessionChoices) == 0 {
		m.sessionSelection = 0
		return
	}
	m.sessionSelection = min(max(0, m.sessionSelection), len(m.sessionChoices)-1)
}

// handleSessionResumed 切换当前会话、重绘历史并启动新订阅等待。
func (m *model) handleSessionResumed(message sessionResumedMessage) tea.Cmd {
	if message.err != nil {
		if message.target == resumeFromSubagent {
			m.slashMode = slashMenuSubagents
			m.sessionError = message.err
		} else {
			m.switcherSwitching = false
			m.switcherError = message.err
		}
		m.scrollTranscriptToBottom()
		return nil
	}

	previousSessionID := m.sessionID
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
	// 切到正在运行的会话时沿用列表里的轮次状态，Esc 取消和 Tab 排队
	// 不用等下一个轮次事件才生效。
	m.running = message.entry.Status == runtime.TurnRunning
	m.starting = false
	m.activeTurnID = message.entry.TurnID
	m.lastTurnID = message.entry.TurnID
	m.startedAt = message.entry.StartedAt
	m.completedElapsed = 0
	m.queuedCount = 0
	m.contextUsedTokens = 0
	m.helpVisible = false
	m.selection = textSelection{}
	m.occupancy = message.snapshot.Occupancy
	m.inputHistory = nil
	m.pendingImages = nil
	m.imageTasks = 0
	m.imageGeneration++
	m.resetInputHistoryNavigation()
	m.resetReasoning()
	m.closeSlashMenu(true)
	m.closeSwitcher()
	m.restoreHistory(message.snapshot.Messages)
	m.scrollTranscriptToBottom()

	commands := make([]tea.Cmd, 0, 4)
	if wait := waitForSessionEvents(m.events, m.eventGeneration); wait != nil {
		commands = append(commands, wait)
	}
	if m.running {
		commands = append(commands, m.spinner.Tick)
	}
	if previousSessionID != "" && previousSessionID != m.sessionID {
		commands = append(commands, m.releaseSessionCommand(previousSessionID))
	}
	// 切过去就持有这个会话：其他进程此时打开会看到占用提示。
	commands = append(commands, m.holdSessionCommand(m.sessionID))
	return tea.Batch(commands...)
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
	case slashMenuSubagentsLoading:
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(textSlashSubagentsLoading, menuWidth, "…"),
		))
	case slashMenuResuming:
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(textSlashSessionResuming, menuWidth, "…"),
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
				entry := m.sessionChoices[index]
				status := textSessionStatusBlank
				if entry.Status == runtime.TurnRunning {
					status = m.theme.success.Render(textSessionRunningMark)
				}
				body := subagentChoiceText(
					entry,
					m.sessionID,
				)
				lines = append(
					lines,
					m.sessionChoiceLine(
						prefix,
						status,
						body,
						menuWidth,
						index == m.sessionSelection,
						false,
					),
				)
			}
		}
		lines = append(lines, prefix+m.theme.faint.Render(
			ansi.Truncate(textSlashSubagentsHint, menuWidth, "…"),
		))
	case slashMenuModels:
		lines = append(lines, prefix+m.theme.tool.Render(
			ansi.Truncate(textSlashModelTitle, menuWidth, "…"),
		))
		if m.modelError != nil {
			lines = append(lines, prefix+m.theme.error.Render(
				ansi.Truncate(m.modelError.Error(), menuWidth, "…"),
			))
		}
		current := ""
		if m.modelSwitcher != nil {
			current = m.modelSwitcher.CurrentModel()
		}
		start, end := commandChoiceWindow(m.modelSelection, len(m.modelChoices))
		for index := start; index < end; index++ {
			name := m.modelChoices[index]
			line := "  " + name
			if name == current {
				line += " " + textSlashModelCurrentSuffix
			}
			if index == m.modelSelection {
				line = "› " + name
				if name == current {
					line += " " + textSlashModelCurrentSuffix
				}
				lines = append(
					lines,
					m.slashSelectedLine(prefix, line, menuWidth),
				)
				continue
			}
			lines = append(lines, prefix+m.theme.muted.Render(
				ansi.Truncate(line, menuWidth, "…"),
			))
		}
		lines = append(lines, prefix+m.theme.faint.Render(
			ansi.Truncate(textSlashModelHint, menuWidth, "…"),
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

// sessionChoiceLine 渲染一行会话。
//
// 行首只有三格：选中光标、运行状态和分隔空格。空闲会话的状态格留白，
// 不画占位符号。
func (m *model) sessionChoiceLine(
	prefix string,
	status string,
	body string,
	width int,
	selected bool,
	dim bool,
) string {
	width = max(1, width)
	const leading = 3
	bodyWidth := max(1, width-leading)
	body = ansi.Truncate(body, bodyWidth, "…")
	if selected {
		if padding := bodyWidth - ansi.StringWidth(body); padding > 0 {
			body += strings.Repeat(" ", padding)
		}
		return prefix +
			m.theme.menuSelectedMarker.Render("›") +
			status + " " +
			m.theme.menuSelected.Render(body)
	}
	style := m.theme.muted
	if dim {
		style = m.theme.faint
	}
	return prefix + " " + status + " " + style.Render(body)
}

// subagentChoiceText 返回子代理会话行中除去状态标记的说明文字。
func subagentChoiceText(entry runtime.SessionEntry, currentSessionID string) string {
	session := entry.Session
	body := sessionChoiceTitle(session)
	tags := make([]string, 0, 4)
	if session.AgentType == domain.AgentTypeMain {
		tags = append(tags, textSlashSubagentMain)
	} else {
		tags = append(tags, textSlashSubagentChild)
	}
	if entry.Status == runtime.TurnRunning {
		tags = append(tags, textSlashSubagentRunning)
	}
	if session.ID == currentSessionID {
		tags = append(tags, textSlashSubagentCurrent)
	}
	if session.TurnCount > 0 {
		tags = append(tags, fmt.Sprintf(textSwitcherTurnCount, session.TurnCount))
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
