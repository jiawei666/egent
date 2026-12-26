package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

const (
	// maxVisibleCommandChoices 是斜杠菜单同时显示的命令行数。
	maxVisibleCommandChoices = 10
)

// errGoalEditUsage 是 /goal edit 缺少新判据时的用法提示。
var errGoalEditUsage = errors.New("usage: /goal edit <new objective>")

// slashMenuMode 标识输入框斜杠命令系统的当前状态。
type slashMenuMode int

const (
	// slashMenuHidden 表示没有显示斜杠菜单。
	slashMenuHidden slashMenuMode = iota
	// slashMenuCommands 表示正在选择斜杠命令。
	slashMenuCommands
	// slashMenuResuming 表示正在切换到选中的会话。
	slashMenuResuming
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
	// subcommands 是命令名后面可接的子命令；为空表示该命令不收参数。
	subcommands []slashSubcommand
}

// slashSubcommand 是系统命令后面可以接的子命令。
//
// 子命令只在菜单里参与补全和说明，不引入新的命令层级：整行输入仍然由
// 「命令名 + 空格 + 子命令」构成，交付给同一套执行路径。
type slashSubcommand struct {
	// name 是子命令名称，不包含斜杠。
	name string
	// description 是菜单中的说明。
	description string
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
			name:         "goal",
			description:  textSlashCommandGoal,
			group:        slashGroupSystem,
			allowRunning: true,
			subcommands: []slashSubcommand{
				{name: "clear", description: textSlashGoalSubcommandClear},
				{name: "edit", description: textSlashGoalSubcommandEdit},
				{name: "pause", description: textSlashGoalSubcommandPause},
				{name: "resume", description: textSlashGoalSubcommandResume},
			},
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

// slashInput 是一段斜杠输入拆出的命令名和参数。
type slashInput struct {
	// name 是命令名，不含开头的斜杠。
	name string
	// args 是命令名之后的原始文本。
	args string
	// hasArgs 表示命令名后面已经出现过空格。
	hasArgs bool
	// ok 表示这是一段可以参与补全的斜杠输入。
	ok bool
}

// parseSlashInput 拆解输入框里的斜杠输入。
//
// 只有命令名后面那一个空格是分隔符：出现换行或制表符说明用户在写正文，
// 不再当作命令补全。
func (m *model) parseSlashInput() slashInput {
	value := m.composer.Value()
	if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\r\n\t") {
		return slashInput{}
	}
	name, args, hasArgs := strings.Cut(strings.TrimPrefix(value, "/"), " ")
	// 只键入一个斜杠时 name 为空，此时按空前缀列出全部候选；
	// 而 “/ ” 已经是参数位置，没有父命令就不算有效输入。
	if strings.TrimSpace(name) == "" && hasArgs {
		return slashInput{}
	}
	return slashInput{name: name, args: args, hasArgs: hasArgs, ok: true}
}

// matchingSlashCommands 返回输入内容匹配的斜杠命令或子命令。
//
// 系统命令按前缀匹配，技能按子串匹配：技能名常带项目前缀（如
// egent-npm-release），只键入 release 也要能找到它。命令名后面已经出现
// 空格时，敲的就不是命令名而是这条命令的参数，候选换成它的子命令。
func (m *model) matchingSlashCommands() []slashCommand {
	input := m.parseSlashInput()
	if !input.ok {
		return nil
	}
	if input.hasArgs {
		return m.matchingSubcommands(input)
	}
	query := strings.ToLower(input.name)
	commands := m.skillSlashCommands()
	matches := make([]slashCommand, 0, len(m.slashCommands)+len(commands))
	for _, command := range m.slashCommands {
		if strings.HasPrefix(strings.ToLower(command.name), query) {
			matches = append(matches, command)
		}
	}
	for _, command := range commands {
		if strings.Contains(strings.ToLower(command.name), query) {
			matches = append(matches, command)
		}
	}
	return matches
}

// matchingSubcommands 返回当前输入位置对应的子命令候选。
//
// 只在一层参数上给建议：参数自己又出现空格，说明用户在写自由文本，
// 这时候继续挂候选只会干扰输入。
func (m *model) matchingSubcommands(input slashInput) []slashCommand {
	if strings.ContainsAny(input.args, " \t") {
		return nil
	}
	parent, ok := m.findSlashCommand(input.name)
	if !ok || len(parent.subcommands) == 0 {
		return nil
	}
	query := strings.ToLower(input.args)
	matches := make([]slashCommand, 0, len(parent.subcommands))
	for _, subcommand := range parent.subcommands {
		if !strings.HasPrefix(strings.ToLower(subcommand.name), query) {
			continue
		}
		matches = append(matches, slashCommand{
			name:         subcommand.name,
			description:  subcommand.description,
			group:        slashGroupSystem,
			allowRunning: parent.allowRunning,
		})
	}
	return matches
}

// findSlashCommand 按名字找一条系统命令。
func (m *model) findSlashCommand(name string) (slashCommand, bool) {
	for _, command := range m.slashCommands {
		if command.group == slashGroupSkill {
			continue
		}
		if strings.EqualFold(command.name, name) {
			return command, true
		}
	}
	return slashCommand{}, false
}

// slashArgumentParent 返回当前输入正在补全哪条命令的参数。
func (m *model) slashArgumentParent() (slashCommand, bool) {
	input := m.parseSlashInput()
	if !input.ok || !input.hasArgs {
		return slashCommand{}, false
	}
	parent, ok := m.findSlashCommand(input.name)
	if !ok || len(parent.subcommands) == 0 {
		return slashCommand{}, false
	}
	return parent, true
}

// skillSlashCommands 把当前会话目录下的技能转换成菜单中的斜杠命令。
//
// 技能只是把正文注入下一轮输入，不依赖轮次状态，因此运行中依然可选。
func (m *model) skillSlashCommands() []slashCommand {
	commands := make([]slashCommand, 0, len(m.skills))
	for _, skill := range m.skills {
		commands = append(commands, slashCommand{
			name:         skill.GetName(),
			description:  oneLine(skill.GetDescription()),
			group:        slashGroupSkill,
			allowRunning: true,
		})
	}
	return commands
}

// slashMenuVisible 报告是否需要拦截回车和上下键。
func (m *model) slashMenuVisible() bool {
	switch m.slashMode {
	case slashMenuCommands, slashMenuResuming, slashMenuModels:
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
	case slashMenuResuming:
		return true
	default:
		return false
	}
}

// completeSlashSelection 把当前选中的命令或子命令补全到输入框。
//
// 补全后自动留一个空格，用户可以接着写参数；菜单是否继续显示交给补全后
// 的输入决定——有子命令的命令切到子命令候选，其余命令收起菜单。
func (m *model) completeSlashSelection() bool {
	if m.slashMode != slashMenuCommands {
		return false
	}
	matches := m.matchingSlashCommands()
	if len(matches) == 0 {
		return false
	}
	candidate := matches[m.slashSelection]
	if parent, ok := m.slashArgumentParent(); ok {
		m.fillCommand(parent.name, candidate.name)
		return true
	}
	m.fillCommand(candidate.name)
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
	m.modelChoices = nil
	m.modelSelection = 0
	m.modelError = nil
	if clearInput {
		m.composer.Reset()
		m.resetInputHistoryNavigation()
	}
}

// setComposerValue 设置输入框内容并把光标移到末尾。
//
// 补全与切换器只改输入框文本，不动 transcript 的滚动位置：输入框固定在
// 底部，改正文跟历史记录看哪一段无关。
func (m *model) setComposerValue(value string) {
	m.composer.SetValue(value)
	m.composer.CursorEnd()
	m.resetInputHistoryNavigation()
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
		// 子命令：父命令和选中的子命令一起执行。
		if parent, ok := m.slashArgumentParent(); ok {
			return m.runSlashCommand(parent, command.name)
		}
		// 技能不走命令执行，只把 /name 补进输入框，由用户继续补任务描述。
		if command.group == slashGroupSkill {
			m.fillCommand(command.name)
			return nil
		}
		return m.runSlashCommand(command, "")
	case slashMenuModels:
		return m.acceptModelSelection()
	}
	return nil
}

// runSlashCommand 执行一条系统命令。
//
// args 是命令名之后的原始参数，目前只有 goal 使用；其余命令忽略参数，
// 让补全出来的 “/clear ” 这类带尾随空格的输入也能照常执行。
func (m *model) runSlashCommand(command slashCommand, args string) tea.Cmd {
	if m.mcpLoading && (command.name == "clear" || (command.name == "goal" && goalActionCreates(strings.TrimSpace(args)))) {
		m.addNotice(textMCPLoadingNotice, "notice:mcp-loading")
		return nil
	}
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
	switch command.name {
	case "clear":
		return m.startNewSession()
	case "compact":
		m.closeSlashMenu(true)
		m.scrollTranscriptToBottom()
		return m.compactCommand()
	case "goal":
		m.closeSlashMenu(true)
		m.scrollTranscriptToBottom()
		return m.goalCommand(args)
	case "model":
		return m.openModelMenu()
	case "exit":
		return tea.Quit
	}
	m.closeSlashMenu(true)
	return nil
}

// runSlashCommandLine 把一整行输入当系统命令执行。
//
// 补全只负责把命令名和空格放进输入框，参数始终是用户自己敲的，所以
// “/goal pause” 这类带参数的写法不会经过菜单，必须在提交前按命令行解析；
// 不是系统命令的输入返回 false，继续按普通对话或技能注入处理。
func (m *model) runSlashCommandLine(text string) (tea.Cmd, bool) {
	if !strings.HasPrefix(text, "/") {
		return nil, false
	}
	name, args, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	command, ok := m.findSlashCommand(strings.TrimSpace(name))
	if !ok {
		return nil, false
	}
	return m.runSlashCommand(command, args), true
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

// fillCommand 把 /name 或 /name sub 填进输入框，光标移到末尾。
//
// 无论补的是哪一层，末尾都留一个空格，并把菜单重新同步一次：下一层还有
// 候选就继续显示，没有了就自然收起。
func (m *model) fillCommand(parts ...string) {
	m.setComposerValue("/" + strings.Join(parts, " ") + " ")
	m.slashSelection = 0
	m.syncSlashMenu()
}

// startNewSession 关闭当前会话，回到等待懒创建的新会话状态。
//
// 新会话不在此时调用 Runtime，仍在下次提交时创建；关闭旧订阅并递增
// 订阅代次，让切换前排队的旧事件被丢弃。旧会话的占用继续由本进程持有，
// 到进程退出才释放。
func (m *model) startNewSession() tea.Cmd {
	if m.subscription != nil {
		m.subscription.Close()
	}
	m.subscription = nil
	m.events = nil
	m.eventGeneration++
	m.sessionID = ""
	m.sessionTitle = textNewSession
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
	m.occupancy = egentv2.Occupancy_OCCUPANCY_UNSPECIFIED
	m.inputHistory = nil
	m.pendingImages = nil
	m.imageTasks = 0
	m.imageGeneration++
	m.resetInputHistoryNavigation()
	m.resetReasoning()
	m.resetSessionPanels()
	// 清空 transcript 后回到欢迎页，和刚启动时的空白界面保持一致。
	m.restoreHistory(nil)
	m.closeSlashMenu(true)
	m.scrollTranscriptToBottom()
	return nil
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
	compaction := func() tea.Msg {
		result, err := client.CompactSession(ctx, sessionID)
		return compactionDoneMessage{compaction: result, err: err}
	}
	return tea.Batch(compaction, m.spinner.Tick)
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
				message.compaction.GetBeforeTokens(),
				message.compaction.GetAfterTokens(),
			),
			"notice:compact",
		)
	}
	m.scrollTranscriptToBottom()
}

// goalCommand 查看、控制或建立会话目标；args 是命令名之后的部分。
//
// 完全等于 pause、resume、clear 的参数算控制动作；edit 后面跟的就是新判据；
// 其余非空文本都当作目标本身：/goal <一句话> 就是“照这个目标干”。
func (m *model) goalCommand(args string) tea.Cmd {
	client := m.client
	generation := m.eventGeneration
	action := strings.TrimSpace(args)
	if client == nil {
		return nil
	}
	ctx := m.ctx
	sessionID := m.sessionID
	if sessionID == "" {
		// 还没有会话时，只有“建立目标”要先建一个：目标挂在会话上，
		// 其余动作都针对已有目标，没有会话就等于没有目标。
		if goalActionCreates(action) {
			return m.startGoalSessionCommand(action)
		}
		return func() tea.Msg {
			return goalLoadedMessage{generation: generation, report: true}
		}
	}
	return func() tea.Msg {
		message := goalLoadedMessage{generation: generation, report: true}
		message.goal, message.notice, message.err = runGoalAction(
			ctx,
			client,
			sessionID,
			action,
		)
		if message.err != nil {
			message.notice = ""
		}
		return message
	}
}

// goalActionCreates 报告 /goal 的参数是不是一个新的目标文本。
func goalActionCreates(action string) bool {
	switch action {
	case "", "pause", "resume", "clear":
		return false
	}
	keyword, _, _ := strings.Cut(action, " ")
	return keyword != "edit"
}

// runGoalAction 按参数执行查看、控制或建立目标，返回目标与要显示的提示。
func runGoalAction(
	ctx context.Context,
	client Client,
	sessionID string,
	action string,
) (*egentv2.Goal, string, error) {
	keyword, rest, _ := strings.Cut(action, " ")
	switch {
	case action == "":
		goal, err := client.Goal(ctx, sessionID)
		return goal, "", err
	case action == "pause":
		goal, err := client.PauseGoal(ctx, sessionID)
		return goal, textGoalPausedNotice, err
	case action == "resume":
		goal, err := client.ResumeGoal(ctx, sessionID)
		return goal, textGoalResumedNotice, err
	case action == "clear":
		return nil, textGoalClearedNotice, client.ClearGoal(ctx, sessionID)
	case keyword == "edit" && strings.TrimSpace(rest) != "":
		goal, err := client.UpdateGoalObjective(ctx, sessionID, rest)
		return goal, textGoalUpdatedNotice, err
	case keyword == "edit":
		return nil, "", errGoalEditUsage
	default:
		// 整段文本都是目标本身，所以这里传 action 而不是关键字。
		response, err := client.CreateGoal(ctx, sessionID, action)
		var goal *egentv2.Goal
		if response != nil {
			goal = response.GetGoal()
		}
		return goal, textGoalCreatedNotice, err
	}
}

// startGoalSessionCommand 为建立目标懒创建一个会话。
//
// 会话建好并订阅事件之后才建目标：Runtime 在空闲会话上会立刻开一轮，
// 订阅晚于建目标就可能漏掉这一轮的开始事件。
func (m *model) startGoalSessionCommand(action string) tea.Cmd {
	ctx := m.ctx
	client := m.client
	title := sessionTitleFromInput(m.sessionTitle, action)
	workingDirectory := m.workingDirectory
	return func() tea.Msg {
		created, err := client.CreateSession(ctx, &egentv2.CreateSessionRequest{
			Title:      title,
			WorkingDir: workingDirectory,
		})
		if err != nil {
			return goalSessionReadyMessage{
				err: fmt.Errorf("create session: %w", err),
			}
		}
		subscription, err := client.SubscribeSession(ctx, created.GetId())
		if err != nil {
			return goalSessionReadyMessage{
				session: created,
				err:     fmt.Errorf("subscribe session: %w", err),
			}
		}
		goal, notice, err := runGoalAction(ctx, client, created.GetId(), action)
		return goalSessionReadyMessage{
			session:      created,
			subscription: subscription,
			goal:         goal,
			notice:       notice,
			err:          err,
		}
	}
}

// switchSessionCommand 异步加载历史消息并订阅要切换到的会话。
func (m *model) switchSessionCommand(entry *egentv2.SessionSummary) tea.Cmd {
	client := m.client
	ctx := m.ctx
	sessionID := entry.GetSession().GetId()
	return func() tea.Msg {
		if client == nil {
			return sessionResumedMessage{
				err: fmt.Errorf("tui: client is nil"),
			}
		}
		subscription, err := client.SubscribeSession(ctx, sessionID)
		if err != nil {
			return sessionResumedMessage{
				err: fmt.Errorf("subscribe session: %w", err),
			}
		}
		snapshot, messages, err := client.LoadSession(ctx, sessionID)
		if err != nil {
			subscription.Close()
			return sessionResumedMessage{
				err: fmt.Errorf("load session: %w", err),
			}
		}
		return sessionResumedMessage{
			snapshot:     snapshot,
			messages:     messages,
			subscription: subscription,
			entry:        entry,
		}
	}
}

// handleSessionResumed 切换当前会话、重绘历史并启动新订阅等待。
func (m *model) handleSessionResumed(message sessionResumedMessage) tea.Cmd {
	if message.err != nil {
		m.switcherSwitching = false
		m.switcherError = message.err
		m.scrollTranscriptToBottom()
		return nil
	}

	oldSubscription := m.subscription
	m.subscription = message.subscription
	if message.subscription != nil {
		m.events = message.subscription.Events()
	}
	if oldSubscription != nil {
		oldSubscription.Close()
	}
	m.eventGeneration++
	session := message.snapshot.GetSession()
	m.sessionID = session.GetId()
	m.sessionTitle = session.GetTitle()
	// 先清掉上一个会话的清单和目标，再由下面的查询回填新会话的那一份。
	m.resetSessionPanels()
	// 目录变化要重设窗口标题：多个窗口并排时靠标题区分项目。
	titleChanged := false
	if workingDir := session.GetWorkingDir(); workingDir != "" {
		titleChanged = m.workingDirectory != workingDir
		m.workingDirectory = workingDir
		m.gitBranch = detectGitBranch(m.ctx, workingDir)
	}
	m.sessionReady = true
	m.sessionClosed = false
	// 切到正在运行的会话时沿用列表里的轮次状态，Esc 取消和 Tab 排队
	// 不用等下一个轮次事件才生效。
	m.running = summaryStatus(message.entry) == egentv2.TurnStatus_TURN_STATUS_RUNNING
	m.starting = false
	m.activeTurnID = summaryTurnID(message.entry)
	m.lastTurnID = summaryTurnID(message.entry)
	m.startedAt = summaryStartedAt(message.entry)
	m.completedElapsed = 0
	m.queuedCount = 0
	m.contextUsedTokens = 0
	m.helpVisible = false
	m.selection = textSelection{}
	m.occupancy = message.snapshot.GetOccupancy()
	m.inputHistory = nil
	m.pendingImages = nil
	m.imageTasks = 0
	m.imageGeneration++
	m.resetInputHistoryNavigation()
	m.resetReasoning()
	m.closeSlashMenu(true)
	m.closeSwitcher()
	m.restoreHistory(message.messages)
	m.scrollTranscriptToBottom()

	commands := make([]tea.Cmd, 0, 4)
	if wait := waitForSessionEvents(m.events, m.eventGeneration); wait != nil {
		commands = append(commands, wait)
	}
	if m.running {
		commands = append(commands, m.spinner.Tick)
	}
	if titleChanged {
		commands = append(commands, tea.SetWindowTitle(m.windowTitle()), m.loadSkillsCommand())
	}
	// 切过去就持有这个会话：其他进程此时打开会看到占用提示。切走的会话
	// 不释放，持有一直持续到本进程退出。
	commands = append(commands, m.holdSessionCommand(m.sessionID))
	commands = append(commands, m.loadGoalCommand(), m.loadTodoCommand())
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
	lines := make([]string, 0, maxVisibleCommandChoices+3)
	switch m.slashMode {
	case slashMenuCommands:
		matches := m.matchingSlashCommands()
		runnable := m.hasRunnableSlashCommand(matches)
		start, end := commandChoiceWindow(m.slashSelection, len(matches))
		// 参数位置的候选是子命令：标题写父命令，候选行不重复斜杠，
		// 让人一眼看出这是在给 /goal 补参数而不是新命令。
		if parent, ok := m.slashArgumentParent(); ok {
			lines = append(lines, prefix+m.theme.tool.Render(
				ansi.Truncate("/"+parent.name, menuWidth, "…"),
			))
			for index := start; index < end; index++ {
				candidate := matches[index]
				line := "  " + candidate.name + "  " + candidate.description
				if index == m.slashSelection {
					line = "› " + candidate.name + "  " + candidate.description
					lines = append(lines, m.slashSelectedLine(prefix, line, menuWidth))
					continue
				}
				lines = append(
					lines,
					prefix+m.theme.muted.Render(ansi.Truncate(line, menuWidth, "…")),
				)
			}
			lines = append(lines, prefix+m.theme.faint.Render(
				ansi.Truncate(textSlashCommandsHint, menuWidth, "…"),
			))
			break
		}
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
	case slashMenuResuming:
		lines = append(lines, prefix+m.theme.muted.Render(
			ansi.Truncate(textSlashSessionResuming, menuWidth, "…"),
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
func sessionChoiceTitle(session *egentv2.Session) string {
	title := oneLine(session.GetTitle())
	if title == "" {
		return textNewSession
	}
	return title
}
