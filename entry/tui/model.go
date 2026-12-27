package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	rpc "github.com/jiawei666/egent/entry/client"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// model 是 Bubble Tea 的终端界面状态。
type model struct {
	// ctx 是 TUI 和 Runtime 动作共用的生命周期上下文。
	ctx context.Context
	// client 是 Runtime 的最小操作集合。
	client Client
	// sessionID 是当前展示的会话标识。
	sessionID string
	// sessionTitle 是会话标题。
	sessionTitle string
	// sessionReady 表示当前会话已创建并建立了事件订阅。
	sessionReady bool
	// modelName 是状态栏展示的模型名称。
	modelName string
	// goal 是当前会话的持久目标；没有目标时为空。
	goal *egentv2.Goal
	// todos 是当前会话的本轮清单；没有清单时为空。
	todos []*egentv2.TodoItem
	// planOffset 是清单窗口的起始下标，仅在手动滚动时生效。
	planOffset int
	// planManual 为真表示用户滚过清单窗口，不再自动跟随当前条目。
	planManual bool
	// goalDismissedRevision 是已经展示过并收起的完成态目标版本。
	goalDismissedRevision int64
	// modelSwitcher 提供可切换模型列表并执行切换，为空时不支持 /model。
	modelSwitcher rpc.ModelSwitcher
	// modelChoices 是 /model 面板中的模型列表。
	modelChoices []string
	// modelSelection 是 /model 面板的选中项。
	modelSelection int
	// modelError 是 /model 面板切换失败的原因。
	modelError error
	// contextWindow 是底部栏展示上下文占用时使用的模型窗口 token 上限。
	contextWindow int
	// contextUsedTokens 是最近一次模型调用报告的输入与输出 token 总数。
	contextUsedTokens int
	// workingDirectory 是启动 TUI 时的工作目录。
	workingDirectory string
	// gitBranch 是底部信息行右侧展示的当前分支。
	gitBranch string
	// logPath 是帮助面板展示的进程日志路径。
	logPath string

	// width 是终端宽度。
	width int
	// height 是终端高度。
	height int
	// ready 表示已经收到有效的终端尺寸。
	ready bool
	// viewport 是 transcript 的滚动视口。
	viewport viewport.Model
	// transcript 是当前带 ANSI 样式的完整 transcript，用于视口渲染。
	transcript string
	// transcriptVersion 是 transcript 对应的内容指纹，用来跳过多余的重建。
	transcriptVersion int64
	// chrome 是视口下方固定渲染的状态行、输入卡片和帮助面板。
	//
	// 它们不再放进滚动内容里，心跳只需要重画这几行，transcript 不必跟着重建。
	chrome string
	// scrollToBottom 表示下一次视口刷新必须强制回到底部。
	scrollToBottom bool
	// selection 是当前鼠标文本选择。
	selection textSelection
	// composer 是底部多行输入框。
	composer textarea.Model
	// composerWrap 缓存草稿上一次的软换行结果，键是草稿原文和换行宽度。
	//
	// 每帧都要拿显示行：滚动、心跳、每次按键都会重绘固定栏。草稿没变时
	// 复用上次结果，否则粘贴进来的长文本每帧都要按整段内容重新折一次行。
	composerWrap composerWrapCache
	// inputHistory 保存成功发送过的用户输入，最新输入位于末尾。
	inputHistory []string
	// historyIndex 是当前回放的历史位置，-1 表示不在历史回放中。
	historyIndex int
	// pendingImages 是等待随下一条消息发送的图片引用。
	pendingImages []*egentv2.Attachment
	// imageTasks 是仍在读取剪贴板或处理图片的数量。
	imageTasks int
	// imageGeneration 标识当前输入状态，用于丢弃切换会话前的图片处理结果。
	imageGeneration uint64
	// spinner 是运行状态动画。
	spinner spinner.Model
	// writeClipboard 把选择文本写入系统剪贴板，测试中可以替换。
	writeClipboard func(string) error
	// readClipboardImage 读取系统剪贴板图片，测试中可以替换。
	readClipboardImage func(context.Context) (clipboardImage, error)
	// readClipboardText 读取系统剪贴板文本，测试中可以替换。
	readClipboardText func() (string, error)

	// theme 是界面样式集合。
	theme theme
	// markdown 是当前宽度的 Markdown 渲染器。
	markdown *markdownRenderer
	// markdownWidth 是 Markdown 渲染器对应的内容宽度。
	markdownWidth int

	// blocks 是按显示顺序保存的 transcript 块。
	blocks []*block
	// blockIndex 提供按 key 查找 transcript 块。
	blockIndex map[string]*block
	// nextBlockID 分配用户提示等块的序号。
	nextBlockID int
	// blockAdds 是已追加过的块总数，只增不减。
	//
	// 指纹不能只看当前块数：到达展示上限后追加一块会同时丢弃一块，被丢弃的
	// 块 revision 恰好是 1 时，块数与 revision 之和的净变化为 0，指纹不变就
	// 不会重建 transcript，新块（例如刚确认插入的插话）要等到下一次 revision
	// 变化才出现。用单调计数保证每次追加都改变指纹。
	blockAdds int64

	// events 是会话订阅事件通道。
	events <-chan *egentv2.SessionEvent
	// subscription 是当前会话订阅。
	subscription rpc.EventStream
	// eventGeneration 标识当前会话订阅代次，用于丢弃切换前的旧消息。
	eventGeneration uint64

	// running 表示当前有轮次或工具正在执行。
	running bool
	// starting 表示已经提交轮次但尚未收到启动结果。
	starting bool
	// compacting 表示主动压缩正在进行，完成前不允许发送消息或再次压缩。
	compacting bool
	// activeTurnID 是当前可取消或注入的轮次标识。
	activeTurnID string
	// lastTurnID 是界面最近看到的轮次标识，轮次结束后继续保留用于调试。
	lastTurnID string
	// submitPending 表示 Enter 的提交还在等待，看后面是否还有粘贴内容。
	submitPending bool
	// submitSeq 是延迟提交的序号，用来丢弃已经取消的那次提交。
	submitSeq int
	// pasteStreamUntil 表示当前还处在一次粘贴里。
	pasteStreamUntil time.Time
	// quitPending 表示已经按过一次 ctrl+c，正在等待第二次确认退出。
	quitPending bool
	// quitPendingSeq 标识当前待确认的退出，用于丢弃被取代的到期消息。
	quitPendingSeq uint64
	// runStep 是运行中状态点的呼吸相位。
	runStep int
	// runStepAt 是上一次推进相位的时间，用来让动画按真实时间走而不是按心跳条数走。
	runStepAt time.Time
	// startedAt 是当前轮次开始时间。
	startedAt time.Time
	// completedElapsed 是最近一次成功轮次的耗时，0 表示不展示完成状态。
	completedElapsed time.Duration
	// completedAt 是最近一次成功轮次的完成时刻，用于展示完成时间。
	completedAt time.Time
	// reasoningSummary 是当前步骤可供展示的推理摘要。
	reasoningSummary string
	// reasoningRaw 是当前步骤的原始思考，用于判断是否正在思考。
	reasoningRaw string
	// thinking 表示当前步骤正在产生思考内容。
	thinking bool
	// thinkingWidth 是乱码区当前宽度，随思考起落逐列推进。
	thinkingWidth int
	// thinkingCollapse 表示乱码区正在回落，回落期间不因新的思考重新扩张。
	//
	// 每个步骤开始时先切换到这个状态：宽度要先逐列收回到初始宽度，再按新
	// 步骤的思考状态重新铺开，否则回落会被紧接而来的思考打断。
	thinkingCollapse bool
	// stepStartStep 是当前步骤开始时的动画相位，用于计算入场进度。
	stepStartStep int
	// modelRetry 是当前状态栏展示的模型请求重试信息。
	modelRetry *egentv2.ModelRetry
	// turnOutcome 是最近一轮的结果状态，空表示还没跑完或已被清掉。
	//
	// 它只在终端状态上报里使用：轮次结束后标签页保留 done 或 error，
	// 直到用户回到窗口或发起新动作。
	turnOutcome programState
	// programStatus 向终端上报运行状态，为空时不支持。
	programStatus *programStatusReporter

	// helpVisible 表示是否显示快捷键帮助。
	helpVisible bool
	// pendingSteers 是已发送但尚未确认插入当前轮次的输入。
	pendingSteers []pendingSteer
	// queuedCount 是已排队但尚未开始的用户输入数量。
	queuedCount int
	// sessionClosed 表示会话事件订阅已经关闭。
	sessionClosed bool
	// slashMode 是输入框斜杠菜单当前的展示状态。
	slashMode slashMenuMode
	// slashCommands 是当前可用的斜杠命令，按展示顺序保存。
	slashCommands []slashCommand
	// slashSelection 是斜杠命令菜单的选中项。
	slashSelection int
	// skills 是当前工作目录下的技能目录缓存，供斜杠菜单使用。
	skills []*egentv2.SkillInfo
	// mcpLoading 表示 MCP 仍在连接，完成前禁止创建会话和启动轮次。
	mcpLoading bool
	// mcpStatusDismissed 表示用户已发出首条消息，启动状态不再展示。
	mcpStatusDismissed bool
	// mcpReady 是后台 MCP 加载结果的投递通道。
	mcpReady <-chan rpc.MCPLoadResult
	// mcpReadyServers 是成功连接的 MCP 服务器数量。
	mcpReadyServers int
	// mcpTools 是 MCP 服务器提供的工具数量。
	mcpTools int
	// mcpFailures 是未连接成功的 MCP 服务器说明。
	mcpFailures []string

	// switcherOpen 表示会话切换器面板已经打开。
	switcherOpen bool
	// switcherEntries 是切换器最近一次加载的会话列表。
	switcherEntries []*egentv2.SessionSummary
	// switcherSelectionID 是被选中会话的标识；空表示没有可切换的会话。
	switcherSelectionID string
	// switcherLoading 表示首次加载会话列表尚未完成。
	switcherLoading bool
	// switcherSwitching 表示正在切换到选中的会话。
	switcherSwitching bool
	// switcherError 是切换器加载或切换失败的原因。
	switcherError error
	// switcherTicking 表示切换器的状态刷新计时器已经启动。
	switcherTicking bool
	// switcherCreating 表示正在输入新建会话的目录。
	switcherCreating bool
	// switcherDraft 是进入目录输入前的草稿，取消时恢复。
	switcherDraft string
	// switcherNotice 是切换器里短暂展示的操作结果，例如刚关闭了哪个会话。
	switcherNotice string
	// switcherNoticeSeq 标识最新一条临时提示，避免旧到期消息提前清掉新提示。
	switcherNoticeSeq int
	// occupancy 表示当前会话是否被其他进程的轮次占用。
	occupancy egentv2.Occupancy
}

// newModel 创建 TUI 初始状态。
func newModel(
	ctx context.Context,
	client Client,
	options Options,
) *model {
	uiTheme := newTheme()
	input := textarea.New()
	input.Prompt = ""
	input.Placeholder = textComposerPlaceholder
	input.ShowLineNumbers = false
	input.CharLimit = 0
	// MaxHeight 同时限制可输入行数；内容应允许超过可见高度，
	// 因此这里保持无上限，由 composerBodyLines 只展示最后十行。
	input.MaxHeight = 0
	// 换行只能来自 Shift/Alt+Enter：Enter 在 handleKey 里就被拦成提交，不会
	// 落到输入框，这里也不给它留插入换行的绑定；ctrl+j 同样不绑，它有终端把
	// Enter 发成 LF，绑上就再也没法提交了。
	//
	// 多数终端把 Shift+Enter 和 Enter 发成同一个字节，稳定可用的是 Alt+Enter；
	// 终端支持 CSI-u 或 modifyOtherKeys 时 Shift+Enter 也走这里。
	input.KeyMap.InsertNewline = key.NewBinding(
		key.WithKeys("alt+enter", "shift+enter"),
	)
	// textarea 默认把 ctrl+t 绑定为交换字符；移除视图切换后一并禁用该动作。
	input.KeyMap.TransposeCharacterBackward = key.NewBinding()
	input.FocusedStyle.Base = uiTheme.text
	input.FocusedStyle.Text = uiTheme.text
	input.FocusedStyle.CursorLine = lipgloss.NewStyle()
	input.FocusedStyle.Placeholder = uiTheme.faint
	input.BlurredStyle = input.FocusedStyle
	input.SetWidth(80)

	uiModel := &model{
		ctx:              ctx,
		client:           client,
		sessionTitle:     textNewSession,
		modelName:        options.ModelName,
		modelSwitcher:    options.ModelSwitcher,
		contextWindow:    max(0, options.ContextWindow),
		workingDirectory: options.WorkingDirectory,
		gitBranch:        options.GitBranch,
		logPath:          options.LogPath,
		viewport:         viewport.New(80, 20),
		composer:         input,
		historyIndex:     -1,
		spinner:          spinner.New(spinner.WithSpinner(scrambleClock)),
		theme:            uiTheme,
		blockIndex:       make(map[string]*block),
		eventGeneration:  1,
		imageGeneration:  1,
		// 状态行一启动就有几列乱码在跳，不在思考时也保持这个宽度。
		thinkingWidth: scrambleIdleColumns,

		slashCommands:      defaultSlashCommands(),
		mcpLoading:         options.MCPLoading,
		mcpReady:           options.MCPReady,
		writeClipboard:     clipboard.WriteAll,
		readClipboardImage: readClipboardImage,
		readClipboardText:  clipboard.ReadAll,
	}
	uiModel.spinner.Style = uiTheme.faint
	uiModel.markdown = newMarkdownRenderer(78, uiTheme)
	uiModel.markdownWidth = 78
	return uiModel
}

// Init 启动输入框、spinner 和会话事件监听。
func (m *model) Init() tea.Cmd {
	commands := []tea.Cmd{m.composer.Focus(), tea.SetWindowTitle(m.windowTitle())}
	// 打开已有会话时先读一次目标和清单：清单可能是上一轮结束时留下的，
	// 等下一步结束才刷会让人以为这一轮没有计划。
	commands = append(commands, m.loadGoalCommand(), m.loadTodoCommand(), m.loadSkillsCommand())
	if wait := waitForSessionEvents(m.events, m.eventGeneration); wait != nil {
		commands = append(commands, wait)
	}
	if m.mcpLoading {
		commands = append(commands, m.spinner.Tick)
	}
	if wait := waitForMCPLoad(m.mcpReady); wait != nil {
		commands = append(commands, wait)
	}
	return tea.Batch(commands...)
}

// Update 处理终端输入、窗口变化和 Runtime 事件。
func (m *model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	// 粘贴内容在分派前先归一化换行，handleKey 与输入框都拿到同一份文本。
	if key, ok := message.(tea.KeyMsg); ok {
		message = normalizePasteNewlines(key)
	}
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		m.width = message.Width
		m.height = message.Height
		m.ready = true
		m.relayout()
		return m, nil

	case tea.KeyMsg:
		if command, handled := m.handleKey(message); handled {
			m.relayout()
			return m, command
		}

	case tea.MouseMsg:
		return m, m.handleMouse(message)

	case tea.BlurMsg:
		// 标签页切到后台时停掉光标闪烁：闪烁每秒两次重绘，后台标签持续
		// 有输出，终端会一直显示它在运行。焦点回来时再恢复。
		m.composer.Blur()
		m.relayout()
		return m, nil

	case tea.FocusMsg:
		// 用户回到窗口就算看过结果了，清掉 done/error。
		m.turnOutcome = ""
		m.relayout()
		if m.inputLocked() {
			return m, nil
		}
		return m, m.composer.Focus()

	case deferredSubmitMessage:
		if !m.submitPending || message.seq != m.submitSeq {
			return m, nil
		}
		if time.Now().Before(m.pasteStreamUntil) {
			// 还在粘贴里：这个换行属于粘贴内容，落成换行即可。
			m.finishDeferredSubmit()
			m.relayout()
			return m, nil
		}
		m.clearDeferredSubmit()
		return m, m.submit()

	case sessionEventMessage:
		if message.generation != m.eventGeneration {
			return m, nil
		}
		live := m.running || m.compacting
		commands := make([]tea.Cmd, 0, len(message.events)+2)
		for _, event := range message.events {
			if command := m.handleSessionEvent(event); command != nil {
				commands = append(commands, command)
			}
		}
		// 轮次可能由 Runtime 自己开出（目标续行），前端没参与 StartTurn，心跳
		// 不会被别处接上；从空闲转成运行时要在这里补一次，否则状态行的乱码区
		// 会永远停在入场占位下划线上。
		if !live && (m.running || m.compacting) {
			commands = append(commands, m.spinner.Tick)
		}
		m.relayout()
		commands = append(commands, waitForSessionEvents(m.events, m.eventGeneration))
		return m, tea.Batch(commands...)

	case sessionClosedMessage:
		if message.generation != m.eventGeneration {
			return m, nil
		}
		m.handleSessionClosed()
		m.relayout()
		return m, nil

	case goalSessionReadyMessage:
		command := m.handleGoalSessionReady(message)
		m.relayout()
		return m, command

	case todoLoadedMessage:
		if message.generation != m.eventGeneration {
			return m, nil
		}
		if message.err == nil {
			m.todos = message.todos
		}
		m.relayout()
		return m, nil

	case skillsLoadedMessage:
		// 目录已经切走时丢弃旧结果：技能目录跟会话的工作目录走。
		if message.workingDirectory != m.workingDirectory || message.err != nil {
			return m, nil
		}
		m.skills = message.skills
		m.syncSlashMenu()
		return m, nil

	case goalLoadedMessage:
		if message.generation != m.eventGeneration {
			return m, nil
		}
		if message.err != nil {
			if m.lockIfOccupied(message.err) {
				m.addNotice(textSessionOccupiedNotice, "notice:session-occupied")
				m.relayout()
			} else if rpc.ReasonOf(message.err) == egentv2.Reason_REASON_NOT_FOUND {
				m.addNotice(textGoalMissingNotice, "goal:missing")
			} else {
				m.addNotice(message.err.Error(), "goal:error")
			}
			m.scrollTranscriptToBottom()
			return m, nil
		}
		linger := m.applyGoal(message.goal)
		// 用户敲 /goal 查看时没有目标要给一句说明，避免看起来毫无反应；
		// 后台刷新（步末、轮末、打开会话）读不到目标就静默。
		if message.goal == nil && message.notice == "" && message.report {
			m.addNotice(textGoalMissingNotice, "goal:missing")
		}
		if message.notice != "" {
			m.addNotice(message.notice, "goal:notice")
		}
		m.relayout()
		return m, linger

	case goalCompletedMessage:
		if m.goal == nil || m.goal.GetStatus() != egentv2.GoalStatus_GOAL_STATUS_COMPLETED ||
			goalStamp(m.goal) != message.stamp {
			return m, nil
		}
		m.goalDismissedRevision = message.stamp
		m.goal = nil
		m.resetPlanWindow()
		m.relayout()
		return m, nil

	case mcpLoadedMessage:
		m.handleMCPLoaded(message)
		m.relayout()
		if m.mcpStatusVisible() {
			return m, tea.Tick(mcpStatusLingerTime, func(time.Time) tea.Msg {
				return mcpStatusExpiredMessage{}
			})
		}
		return m, nil

	case mcpStatusExpiredMessage:
		if m.mcpStatusDismissed {
			return m, nil
		}
		m.mcpStatusDismissed = true
		m.relayout()
		return m, nil

	case quitConfirmExpiredMessage:
		if !m.quitPending || message.seq != m.quitPendingSeq {
			return m, nil
		}
		m.quitPending = false
		m.relayout()
		return m, nil

	case switcherNoticeExpiredMessage:
		if m.switcherNotice == "" || message.seq != m.switcherNoticeSeq {
			return m, nil
		}
		m.switcherNotice = ""
		m.relayout()
		return m, nil

	case switcherClosedMessage:
		command := m.handleSwitcherClosed(message)
		m.relayout()
		return m, command

	case switcherLoadedMessage:
		command := m.handleSwitcherLoaded(message)
		m.relayout()
		return m, command

	case switcherRefreshMessage:
		if !m.switcherOpen {
			return m, nil
		}
		return m, tea.Batch(m.loadSwitcherCommand(), switcherRefreshTick())

	case occupancyLoadedMessage:
		command := m.handleOccupancyLoaded(message)
		m.relayout()
		return m, command

	case sessionHoldMessage:
		m.handleSessionHold(message)
		m.relayout()
		return m, nil

	case compactionDoneMessage:
		m.lockIfOccupied(message.err)
		m.handleCompactionDone(message)
		m.relayout()
		return m, nil

	case sessionReadyMessage:
		command := m.handleSessionReady(message)
		m.relayout()
		return m, command

	case sessionResumedMessage:
		command := m.handleSessionResumed(message)
		m.relayout()
		return m, command

	case turnStartedMessage:
		m.handleTurnStarted(message)
		m.relayout()
		if m.running {
			return m, m.spinner.Tick
		}
		return m, nil

	case actionDoneMessage:
		command := m.handleActionDone(message)
		m.relayout()
		return m, command

	case imagePastedMessage:
		m.handleImagePasted(message)
		m.relayout()
		return m, nil

	case clipboardTextPastedMessage:
		m.handleClipboardTextPasted(message)
		m.relayout()
		return m, nil

	case spinner.TickMsg:
		var command tea.Cmd
		// 心跳可能不止一条链（前端发起和 Runtime 发起的轮次各 arm 一次），相位
		// 按真实时间推进：每满一个 FPS 才走一帧，链多了也不会变快。
		now := time.Now()
		if elapsed := now.Sub(m.runStepAt); m.runStepAt.IsZero() || elapsed >= scrambleFPS {
			m.runStep++
			m.runStepAt = now
			m.advanceThinking()
		}
		m.spinner, command = m.spinner.Update(message)
		animating := m.running || m.compacting || m.mcpLoading
		if command == nil && animating {
			// 心跳标识对不上时 Update 不再返回下一条 tick，链就断了：状态行
			// 乱码和进行中步骤的 spinner 会永久停在某一帧。这里接上。
			command = m.spinner.Tick
		}
		m.relayout()
		if animating {
			return m, command
		}
		return m, nil
	}

	var command tea.Cmd
	if m.submitPending && insertsComposerText(message) {
		// Enter 之后紧接着又有文本进来：这是粘贴里的换行，不是提交。
		m.finishDeferredSubmit()
	}
	// 输入框正文由 composerBodyLines 自己渲染，不依赖 textarea 的内部视口，
	// 避免视口随高度变化滚动而让光标落到看不见的行上。
	// 输入框固定在底部、不在滚动内容里，打字不再需要把 transcript 带回底部：
	// 正在翻历史的人不会因为敲一个字就被弹回末尾。跟随底部只在追加内容时
	// 由 scrollTranscriptToBottom 显式请求。
	before := m.composer.Value()
	m.composer, command = m.composer.Update(message)
	after := m.composer.Value()
	if after != before && m.historyIndex >= 0 {
		m.resetInputHistoryNavigation()
	}
	m.syncSlashMenu()
	m.relayout()
	return m, command
}

// normalizePasteNewlines 把粘贴内容中的 CRLF 统一成 LF。
//
// 输入框内部会把 \r 和 \n 都替换成换行，直接粘贴 Windows 换行文本
// 会在每次换行处多出一个空行。
func normalizePasteNewlines(message tea.KeyMsg) tea.KeyMsg {
	if !message.Paste || message.Type != tea.KeyRunes {
		return message
	}
	text := string(message.Runes)
	if !strings.ContainsRune(text, '\r') {
		return message
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	message.Runes = []rune(strings.ReplaceAll(text, "\r", "\n"))
	return message
}

// isOccupancyRefreshKey 报告按键是否是"重新检查会话占用"的快捷键。
//
// Ctrl+G 是主键，F5 作为兜底。bubbletea v1 无法把 Ctrl+Shift+R 识别成独立
// 按键，Ctrl+R 又常被终端拿去做反向搜索，两者都不绑定。
func isOccupancyRefreshKey(message tea.KeyMsg) bool {
	switch message.String() {
	case "ctrl+g", "f5":
		return true
	}
	return false
}

// inputLockAllowed 报告输入框封住时仍然可用的按键。
func inputLockAllowed(message tea.KeyMsg) bool {
	switch message.String() {
	case "ctrl+c", "tab", "esc", "?",
		"pgup", "pgdown", "home", "end",
		"ctrl+home", "ctrl+end", "shift+home", "shift+end",
		"ctrl+shift+home", "ctrl+shift+end", "ctrl+u", "ctrl+d":
		return true
	}
	return false
}

// discardDraft 丢弃输入框草稿，返回是否确实有草稿被丢掉。
//
// ctrl+c 先丢草稿再退出：输入框有文字或已附加图片时只清空，不结束进程，
// 避免误触直接丢掉正在写的长输入；草稿为空时再按一下才退出。
func (m *model) discardDraft() bool {
	if strings.TrimSpace(m.composer.Value()) == "" && len(m.pendingImages) == 0 {
		return false
	}
	m.closeSlashMenu(true)
	m.clearDeferredSubmit()
	m.pasteStreamUntil = time.Time{}
	m.pendingImages = nil
	// 递增代数丢弃正在处理的粘贴结果，避免清空后又插回输入框。
	m.imageTasks = 0
	m.imageGeneration++
	return true
}

// confirmQuit 处理草稿为空时的 ctrl+c：第一次按下只进入待确认状态并给出提示，
// 在 quitConfirmWindow 内再按一次才真正结束进程，避免误触直接退出。
func (m *model) confirmQuit() tea.Cmd {
	if m.quitPending {
		return tea.Quit
	}
	m.quitPending = true
	m.quitPendingSeq++
	seq := m.quitPendingSeq
	return tea.Tick(quitConfirmWindow, func(time.Time) tea.Msg {
		return quitConfirmExpiredMessage{seq: seq}
	})
}

// clearQuitConfirm 放弃待确认的退出，并让已排定的到期消息失效。
func (m *model) clearQuitConfirm() {
	m.quitPending = false
	m.quitPendingSeq++
}

// handleKey 处理 TUI 级快捷键；未处理的按键交给 composer。
//
// 会话切换器打开时优先处理：它覆盖输入区，浏览列表时按键不能落到草稿。
func (m *model) handleKey(message tea.KeyMsg) (tea.Cmd, bool) {
	// 待确认的退出只认 ctrl+c：按了别的键说明用户还在操作，提示随之收起。
	if m.quitPending && message.String() != "ctrl+c" {
		m.clearQuitConfirm()
	}
	if m.switcherOpen {
		return m.handleSwitcherKey(message)
	}
	// 会话被别的进程占用时输入框封住：只放行退出、切换会话、帮助、滚动和
	// 主动刷新或接管，其余按键不落到输入框。
	if m.inputLocked() {
		if message.Type == tea.KeyCtrlT {
			return m.requestHold(m.sessionID, true), true
		}
		if isOccupancyRefreshKey(message) {
			return m.loadOccupancyCommand(), true
		}
		if !inputLockAllowed(message) {
			return nil, true
		}
	}

	if message.Type == tea.KeyRunes {
		if paths := imagePathsFromText(string(message.Runes)); len(paths) > 0 {
			m.imageTasks += len(paths)
			return m.pasteImagePathsCommand(paths), true
		}
	}

	if m.slashMenuVisible() {
		switch message.String() {
		case "ctrl+c":
			if m.discardDraft() {
				m.clearQuitConfirm()
				return nil, true
			}
			return m.confirmQuit(), true
		case "esc":
			// 菜单里按 Esc 直接收起整层，不退回命令列表。
			m.closeSlashMenu(true)
			return nil, true
		case "enter":
			return m.acceptSlashSelection(), true
		case "tab":
			m.completeSlashSelection()
			return nil, true
		case "up":
			m.moveSlashSelection(-1)
			return nil, true
		case "down":
			m.moveSlashSelection(1)
			return nil, true
		}
		// 会话选择器只允许上下选择；命令菜单要放行其余按键，
		// 否则用户无法继续输入过滤词。
		if m.slashMode != slashMenuCommands {
			return nil, true
		}
	}

	switch message.String() {
	case "ctrl+c":
		if m.discardDraft() {
			m.clearQuitConfirm()
			return nil, true
		}
		return m.confirmQuit(), true

	case "?":
		if strings.TrimSpace(m.composer.Value()) == "" {
			m.helpVisible = !m.helpVisible
			return nil, true
		}

	case "esc":
		if m.helpVisible {
			m.helpVisible = false
			return nil, true
		}
		if m.running {
			return m.cancelTurnCommand(), true
		}
		return nil, true

	case "enter":
		if m.helpVisible {
			m.helpVisible = false
			return nil, true
		}
		return m.deferSubmit(), true

	case "tab":
		// Tab 只负责补全和会话切换，不会发送或排队当前草稿；
		// 斜杠命令补全在更上面的菜单分支里已经优先处理。
		return m.toggleSwitcher(), true

	case "ctrl+v":
		m.imageTasks++
		return m.pasteClipboardCommand(), true

	case "backspace":
		if m.composer.Value() == "" && len(m.pendingImages) > 0 {
			m.pendingImages = m.pendingImages[:len(m.pendingImages)-1]
			return nil, true
		}

	case "up":
		if m.recallPreviousInput() {
			return nil, true
		}
	case "down":
		if m.recallNextInput() {
			return nil, true
		}
	case "home", "ctrl+home", "shift+home", "ctrl+shift+home":
		m.viewport.GotoTop()
		return nil, true
	case "end", "ctrl+end", "shift+end", "ctrl+shift+end":
		m.viewport.GotoBottom()
		return nil, true
	case "ctrl+a":
		if strings.TrimSpace(m.composer.Value()) == "" {
			m.viewport.GotoTop()
			return nil, true
		}
	case "ctrl+e":
		if strings.TrimSpace(m.composer.Value()) == "" {
			m.viewport.GotoBottom()
			return nil, true
		}
	case "pgup":
		m.viewport.PageUp()
		return nil, true
	case "pgdown":
		m.viewport.PageDown()
		return nil, true
	case "ctrl+u":
		if strings.TrimSpace(m.composer.Value()) == "" {
			m.viewport.HalfPageUp()
			return nil, true
		}
	case "ctrl+d":
		if strings.TrimSpace(m.composer.Value()) == "" {
			m.viewport.HalfPageDown()
			return nil, true
		}
	}
	return nil, false
}

// insertsComposerText 报告这条消息会不会往输入框里放文字。
func insertsComposerText(message tea.Msg) bool {
	key, ok := message.(tea.KeyMsg)
	if !ok {
		return false
	}
	switch key.Type {
	case tea.KeyRunes, tea.KeySpace:
		return true
	}
	return false
}

// deferSubmit 把 Enter 的提交延后一小段时间。
//
// 终端把一次粘贴写进来时会拆成好几段，段与段之间就是换行：如果每个换行都当
// Enter 提交，一条多行文本会被拆成好几条消息发出去（第一行开轮次，后面每行
// 变成插话）。延后一小段再提交，期间只要有新的文字进来就说明那是粘贴里的
// 换行，把这个 Enter 落成换行，整段文本留在输入框里由用户自己发送。
func (m *model) deferSubmit() tea.Cmd {
	m.submitPending = true
	m.submitSeq++
	seq := m.submitSeq
	return tea.Tick(submitDelay, func(time.Time) tea.Msg {
		return deferredSubmitMessage{seq: seq}
	})
}

// finishDeferredSubmit 把待提交的 Enter 落成换行，并取消已排定的提交。
func (m *model) finishDeferredSubmit() {
	m.submitPending = false
	m.submitSeq++
	m.pasteStreamUntil = time.Now().Add(pasteStreamWindow)
	m.composer.InsertRune('\n')
}

// clearDeferredSubmit 取消待提交的 Enter。
func (m *model) clearDeferredSubmit() {
	m.submitPending = false
	m.submitSeq++
}

// deferredSubmitMessage 是延迟提交到期。
type deferredSubmitMessage struct {
	// seq 是排定时的序号，用来丢弃已取消的那次提交。
	seq int
}

// submit 发送新轮次或向运行中的轮次注入输入。
func (m *model) submit() tea.Cmd {
	display := strings.TrimRight(m.composer.Value(), "\r\n")
	text, images := extractImageReferences(display, m.pendingImages)
	if len(images) > 0 {
		text = strings.TrimSpace(text)
	}
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return nil
	}
	// 带参数的系统命令不在斜杠菜单里（菜单要求输入不含空格），提交前先按
	// 命令行解析，否则 “/goal pause” 会当成聊天内容发给模型。纯图片输入
	// 不可能是命令，直接跳过。
	if len(images) == 0 {
		if command, handled := m.runSlashCommandLine(display); handled {
			return command
		}
	}
	if m.mcpLoading {
		m.addNotice(textMCPLoadingNotice, "notice:mcp-loading")
		return nil
	}
	if m.occupancy == egentv2.Occupancy_OCCUPANCY_OTHER_KERNEL {
		m.addNotice(textSessionOccupiedNotice, "notice:session-occupied")
		return nil
	}
	if m.compacting {
		m.addNotice(textCompactingNotice, "notice:compacting")
		return nil
	}
	if m.starting {
		m.addNotice(textTurnStarting, "turn-starting")
		return nil
	}
	if m.imageTasks > 0 {
		m.addNotice(textImageProcessing, "notice:image-processing")
		return nil
	}

	m.mcpStatusDismissed = true
	m.clearCompletedElapsed()
	m.rememberInput(text)
	m.composer.Reset()
	m.pendingImages = nil
	if m.running {
		// 插话先停在输入框上方，等注入事件确认后才落成普通用户块。
		m.addPendingSteer(display, text, images)
		m.scrollTranscriptToBottom()
		return m.interjectCommand(
			text,
			images,
			egentv2.InboxTarget_INBOX_TARGET_NEXT_STEP,
			actionInterject,
		)
	}

	m.running = true
	m.starting = true
	m.startedAt = time.Now()
	m.turnOutcome = ""
	m.resetReasoning()
	m.addUserBlock(display, "")
	m.scrollTranscriptToBottom()
	if !m.sessionReady {
		return m.startSessionTurnCommand(text, images)
	}
	return tea.Batch(
		m.startTurnCommand(text, images),
		m.spinner.Tick,
	)
}

// handleMCPLoaded 应用后台 MCP 加载结果并解除启动限制。
func (m *model) handleMCPLoaded(message mcpLoadedMessage) {
	m.removeBlock(m.findBlock("notice:mcp-loading"))
	m.mcpLoading = false
	m.mcpReady = nil
	m.mcpReadyServers = message.result.ReadyServers
	m.mcpTools = message.result.Tools
	m.mcpFailures = append([]string(nil), message.result.Failures...)
	if message.result.Err != nil {
		m.addNotice(
			fmt.Sprintf(textMCPLoadFailed, message.result.Err),
			"notice:mcp-load-failed",
		)
	}
}

// queueMessage 把当前草稿排到运行中轮次之后。
func (m *model) queueMessage() tea.Cmd {
	display := strings.TrimRight(m.composer.Value(), "\r\n")
	text, images := extractImageReferences(display, m.pendingImages)
	if len(images) > 0 {
		text = strings.TrimSpace(text)
	}
	if (strings.TrimSpace(text) == "" && len(images) == 0) || !m.running {
		return nil
	}
	if m.mcpLoading {
		m.addNotice(textMCPLoadingNotice, "notice:mcp-loading")
		return nil
	}
	if m.occupancy == egentv2.Occupancy_OCCUPANCY_OTHER_KERNEL {
		m.addNotice(textSessionOccupiedNotice, "notice:session-occupied")
		return nil
	}
	if m.starting {
		m.addNotice(textTurnStarting, "turn-starting")
		return nil
	}
	if m.imageTasks > 0 {
		m.addNotice(textImageProcessing, "notice:image-processing")
		return nil
	}
	m.rememberInput(text)
	m.composer.Reset()
	m.pendingImages = nil
	m.queuedCount++
	m.addUserBlock(display, "queued")
	m.scrollTranscriptToBottom()
	return m.interjectCommand(
		text,
		images,
		egentv2.InboxTarget_INBOX_TARGET_NEXT_TURN,
		actionQueue,
	)
}

// rememberInput 记录成功发送的输入并重置历史回放状态。
func (m *model) rememberInput(text string) {
	if strings.TrimSpace(text) == "" {
		m.resetInputHistoryNavigation()
		return
	}
	if len(m.inputHistory) == 0 ||
		m.inputHistory[len(m.inputHistory)-1] != text {
		m.inputHistory = append(m.inputHistory, text)
		if len(m.inputHistory) > maxInputHistory {
			m.inputHistory = append(
				[]string(nil),
				m.inputHistory[len(m.inputHistory)-maxInputHistory:]...,
			)
		}
	}
	m.resetInputHistoryNavigation()
}

// recallPreviousInput 把输入框切换到更早的历史输入。
//
// 只有输入框为空时才进入历史回放：已有草稿时上下键交给输入框移动光标，
// 避免把正在写的内容换成历史记录。
func (m *model) recallPreviousInput() bool {
	if len(m.inputHistory) == 0 {
		return false
	}
	if m.historyIndex < 0 && m.composerDraft() {
		return false
	}
	switch {
	case m.historyIndex < 0:
		m.historyIndex = len(m.inputHistory) - 1
	case m.historyIndex > 0:
		m.historyIndex--
	}
	m.setComposerFromHistory(m.inputHistory[m.historyIndex])
	return true
}

// recallNextInput 把输入框切换到更新的一条历史输入，最后回到空输入框。
func (m *model) recallNextInput() bool {
	if m.historyIndex < 0 {
		return false
	}
	switch {
	case m.historyIndex < len(m.inputHistory)-1:
		m.historyIndex++
		m.setComposerFromHistory(m.inputHistory[m.historyIndex])
	default:
		m.resetInputHistoryNavigation()
		m.setComposerFromHistory("")
	}
	return true
}

// composerDraft 返回输入框里是否已有未发送的内容。
func (m *model) composerDraft() bool {
	return strings.TrimSpace(m.composer.Value()) != "" || len(m.pendingImages) > 0
}

// setComposerFromHistory 把历史输入回填到输入框。
//
// 回填只改输入框内容，不动 transcript 的滚动位置：翻历史命令不该把正在
// 浏览的历史记录弹回末尾。
func (m *model) setComposerFromHistory(value string) {
	m.composer.SetValue(value)
	m.composer.CursorEnd()
}

// scrollTranscriptToBottom 请求当前和后续重排都把视口固定在底部。
func (m *model) scrollTranscriptToBottom() {
	m.scrollToBottom = true
	m.viewport.GotoBottom()
}

// resetInputHistoryNavigation 退出历史回放。
func (m *model) resetInputHistoryNavigation() {
	m.historyIndex = -1
}

// cancelTurnCommand 异步取消当前轮次。
func (m *model) cancelTurnCommand() tea.Cmd {
	if m.activeTurnID == "" {
		m.addNotice(textTurnStarting, "turn-starting")
		return nil
	}
	turnID := m.activeTurnID
	client := m.client
	ctx := m.ctx
	return func() tea.Msg {
		return actionDoneMessage{
			kind:   actionCancel,
			turnID: turnID,
			err:    client.CancelTurn(ctx, turnID),
		}
	}
}

// handleSessionEvent 将内核轮次事件应用到 transcript。
func (m *model) handleSessionEvent(sessionEvent *egentv2.SessionEvent) tea.Cmd {
	if sessionID := sessionEvent.GetSessionId(); sessionID != "" &&
		m.sessionID != "" &&
		sessionID != m.sessionID {
		return nil
	}
	turnID := sessionEvent.GetTurnId()
	if turnID != "" {
		m.lastTurnID = turnID
	}
	stepIndex := int(sessionEvent.GetStepSequence())
	occurredAt := timeValue(sessionEvent.GetOccurredAt())
	eventSequence := sessionEvent.GetTurnEventSequence()

	switch payload := sessionEvent.GetPayload().(type) {
	case *egentv2.SessionEvent_TurnStarted:
		// 新一轮开始时内核已经清空清单，窗口回到自动跟随。
		m.todos = nil
		m.resetPlanWindow()
		m.running = true
		m.starting = false
		m.activeTurnID = turnID
		m.startedAt = occurredAt
		m.clearCompletedElapsed()
		m.resetReasoning()
		if m.startedAt.IsZero() {
			m.startedAt = time.Now()
		}
		m.activateQueuedBlocks()
		// 上一轮遗留的插话会被内核升级进这一轮，此时才算真正送达。
		m.commitPendingSteersExcept(turnID)
		// 本轮新增输入里前端没参与的那部分（子代理 或 Agent 写进日志的消息）
		// 跟着轮次开始事件一起到达，直接建成块；用户自己提交的输入已经回显过。
		for _, input := range payload.TurnStarted.GetNewMessages() {
			m.addInjectedMessage(input)
		}

	case *egentv2.SessionEvent_InputInjected:
		// 只有用户插话才认领待插入块；子代理 消息不能把仍在排队的
		// 用户输入误标成已送达。
		message := payload.InputInjected
		kind := message.GetSource().GetKind()
		if message != nil &&
			kind != egentv2.SourceKind_SOURCE_KIND_UNSPECIFIED &&
			kind != egentv2.SourceKind_SOURCE_KIND_USER {
			m.addInjectedMessage(message)
			return nil
		}
		m.commitPendingSteer(turnID)

	case *egentv2.SessionEvent_StepStarted:
		if !m.running {
			m.running = true
			m.starting = false
		}
		m.resetReasoning()
		// 每个步骤重新入场：乱码区先逐列收到初始宽度，再按新步骤的
		// 思考状态铺开。直接砍到初始宽度会看起来像突跳一下。
		m.stepStartStep = m.runStep
		m.thinkingCollapse = m.thinkingWidth > scrambleIdleColumnsFor(m.width)

	case *egentv2.SessionEvent_ModelDelta:
		delta := payload.ModelDelta
		if delta == nil {
			return nil
		}
		m.modelRetry = nil
		if delta.GetReasoningSummary() != "" {
			m.reasoningSummary += delta.GetReasoningSummary()
		}
		if delta.GetReasoning() != "" {
			m.reasoningRaw += delta.GetReasoning()
		}
		if delta.GetReasoning() != "" || delta.GetReasoningSummary() != "" {
			m.thinking = true
		}
		if delta.GetText() != "" {
			m.appendTextBlock(
				fmt.Sprintf("assistant:%s:%d", turnID, stepIndex),
				blockAssistant,
				turnID,
				stepIndex,
				delta.GetText(),
			)
		}

	case *egentv2.SessionEvent_ModelRetry:
		if payload.ModelRetry == nil {
			return nil
		}
		m.modelRetry = payload.ModelRetry

	case *egentv2.SessionEvent_ModelCompleted:
		m.modelRetry = nil
		completed := payload.ModelCompleted
		if usage := completed.GetUsage(); usage != nil {
			if tokens := contextUsageTokens(usage); tokens > 0 {
				m.contextUsedTokens = tokens
			}
		}
		if completed.GetMessage() == nil {
			return nil
		}
		m.completeAssistantMessage(turnID, completed.GetMessage(), false)

	case *egentv2.SessionEvent_ToolStarted:
		call := payload.ToolStarted
		if call == nil {
			return nil
		}
		toolBlock := m.ensureToolBlock(turnID, call)
		toolBlock.running = true
		toolBlock.startedAt = occurredAt
		if toolBlock.startedAt.IsZero() {
			toolBlock.startedAt = time.Now()
		}
		toolBlock.revision++

	case *egentv2.SessionEvent_ToolCompleted:
		result := payload.ToolCompleted
		if result == nil {
			return nil
		}
		toolBlock := m.findBlock(toolBlockKey(turnID, result.GetCallId()))
		if toolBlock == nil {
			toolBlock = &block{
				key:    toolBlockKey(turnID, result.GetCallId()),
				kind:   blockTool,
				turnID: turnID,
			}
			m.addBlock(toolBlock)
		}
		toolBlock.running = false
		toolBlock.finishedAt = occurredAt
		if toolBlock.finishedAt.IsZero() {
			toolBlock.finishedAt = time.Now()
		}
		toolBlock.toolResult = result
		toolBlock.revision++
		// 目标与清单工具一写完仓储就同步一次：它们可能在这一步里刚建好，
		// 等步骤或轮次结束才刷，面板会晚出现几秒甚至几分钟。
		switch {
		case isGoalTool(toolBlock.toolName):
			return m.loadGoalCommand()
		case isTodoTool(toolBlock.toolName):
			return m.loadTodoCommand()
		}

	case *egentv2.SessionEvent_ContextCompacted:
		m.addNotice(textContextCompacted, fmt.Sprintf(
			"compaction:%s:%d",
			turnID,
			eventSequence,
		))

	case *egentv2.SessionEvent_ContextCompactionFailed:
		if failure := payload.ContextCompactionFailed; failure.GetMessage() != "" {
			m.addNotice(textCompactionFailed+failure.GetMessage(), fmt.Sprintf(
				"compaction-failed:%s:%d",
				turnID,
				eventSequence,
			))
		}

	case *egentv2.SessionEvent_StepCompleted:
		m.finishStepBlocks(turnID, stepIndex)
		// 模型可能在刚结束的这一步里建立或更新了目标和清单；不在这里同步
		// 一次，面板就要等到整轮结束才出现（长任务里可能几十分钟看不到它）。
		return tea.Batch(m.loadGoalCommand(), m.loadTodoCommand())

	case *egentv2.SessionEvent_StepFailed:
		if failure := payload.StepFailed; failure.GetMessage() != "" {
			m.addError(errors.New(failure.GetMessage()), "error:turn:"+turnID, turnID)
		}

	case *egentv2.SessionEvent_TurnFinished:
		turn := payload.TurnFinished
		finishedAt := occurredAt
		if turn.GetEndedAt() != nil {
			finishedAt = timeValue(turn.GetEndedAt())
		}
		if turn.GetStatus() == egentv2.TurnStatus_TURN_STATUS_FAILED {
			m.finishTurn(turnID, finishedAt, false)
			m.turnOutcome = programStateError
			m.abandonQueuedBlocks("not sent")
			// 轮次失败时收件箱里的插话会被丢弃，用它们重新开一轮。
			resubmit := m.resubmitPendingSteers()
			if reason := turn.GetFailure().GetMessage(); reason != "" {
				m.addError(errors.New(reason), "error:turn:"+turnID, turnID)
			} else {
				m.addError(
					fmt.Errorf("turn %s failed", turnID),
					"error:turn:"+turnID,
					turnID,
				)
			}
			return resubmit
		}
		m.finishTurn(turnID, finishedAt, true)
		m.turnOutcome = programStateDone
		// 最后一轮可能刚刚完成或阻塞了目标，轮次结束后刷新一次。
		return tea.Batch(m.loadGoalCommand(), m.loadTodoCommand())
	}
	return nil
}

// resetReasoning 清空当前步骤的推理摘要、原始思考和重试提示。
//
// thinking 一并复位：思考结束后乱码区逐列收回，不必等下一个心跳才发现。
func (m *model) resetReasoning() {
	m.reasoningSummary = ""
	m.reasoningRaw = ""
	m.thinking = false
	m.modelRetry = nil
}

// completeAssistantMessage 用完整模型消息校准已流式展示的正文。
func (m *model) completeAssistantMessage(
	turnID string,
	message *egentv2.Message,
	final bool,
) {
	text := messageText(message)
	if text == "" {
		return
	}
	stepIndex := int(message.GetStepSequence())
	key := fmt.Sprintf("assistant:%s:%d", turnID, stepIndex)
	if existing := m.findBlock(key); existing != nil {
		existing.text = text
		existing.streaming = false
		existing.final = existing.final || final
		existing.revision++
		return
	}
	for index := len(m.blocks) - 1; index >= 0; index-- {
		existing := m.blocks[index]
		if existing.kind == blockAssistant && existing.turnID == turnID {
			existing.text = text
			existing.streaming = false
			existing.final = existing.final || final
			existing.revision++
			return
		}
	}
	m.addBlock(&block{
		key:       key,
		kind:      blockAssistant,
		text:      text,
		turnID:    turnID,
		stepIndex: stepIndex,
		final:     final,
		revision:  1,
	})
}

// finishStepBlocks 结束某一步骤仍在流式的块。
func (m *model) finishStepBlocks(turnID string, stepIndex int) {
	for _, current := range m.blocks {
		if current.turnID == turnID && current.stepIndex == stepIndex && current.streaming {
			current.streaming = false
			current.revision++
		}
	}
}

// clearCompletedElapsed 清除最近一次完成耗时和完成时刻。
func (m *model) clearCompletedElapsed() {
	m.completedElapsed = 0
	m.completedAt = time.Time{}
}

// windowTitle 返回终端窗口标题，形如 "egent (repo)"。
//
// 带上工作目录的最后一段，多个窗口并排时能分清是哪个项目。
func (m *model) windowTitle() string {
	directory := strings.TrimRight(m.workingDirectory, "/")
	if index := strings.LastIndex(directory, "/"); index >= 0 {
		directory = directory[index+1:]
	}
	if directory == "" {
		return programStatusApp
	}
	return programStatusApp + " (" + directory + ")"
}

// advanceThinking 按当前思考状态逐列推进乱码区宽度。
//
// 每次心跳只动一列，且回落优先：步骤开始时先把乱码区收回到初始宽度，
// 再按新步骤的思考状态逐列展开。这样扩张和回落都是逐列进行的，不会在
// 步骤边界上忽然变窄。回落只是宽度收窄，不退回占位下划线。
func (m *model) advanceThinking() {
	idle := scrambleIdleColumnsFor(m.width)
	if m.thinkingCollapse {
		m.thinkingWidth = max(idle, m.thinkingWidth-1)
		if m.thinkingWidth <= idle {
			m.thinkingCollapse = false
		}
		return
	}
	switch target := m.thinkingGoal(); {
	case m.thinkingWidth < target:
		m.thinkingWidth++
	case m.thinkingWidth > target:
		m.thinkingWidth--
	}
}

// scrambleLit 返回乱码区当前已经亮起的列数。
//
// 入场按步骤开始后的帧数逐列点亮，落位顺序随机；收窄宽度时直接少掉右侧
// 的列，不再先把字形退回占位下划线。
func (m *model) scrambleLit() int {
	return clamp(m.thinkingFrames()/scrambleBirthInterval, 0, max(0, m.thinkingWidth))
}

// clamp 把 value 限制在 [low, high] 区间内。
func clamp(value int, low int, high int) int {
	return min(max(value, low), high)
}

// thinkingGoal 返回乱码区当前应有的宽度。
func (m *model) thinkingGoal() int {
	if m.thinking {
		return scrambleTargetColumns(m.width)
	}
	return scrambleIdleColumnsFor(m.width)
}

// thinkingFrames 返回当前步骤开始后经过的心跳帧数。
//
// 它决定各列的入场时机：每过 scrambleBirthInterval 帧多亮一列，按随机顺序
// 落位，没落位的格子显示同色占位下划线。
func (m *model) thinkingFrames() int {
	return m.runStep - m.stepStartStep
}

// syncProgramStatus 把当前运行状态上报给终端。
//
// 状态走 OSC 7501（标签页状态文字），进度条走 OSC 9;4（标签页进度条），
// 两者都由终端渲染，这里只负责把状态说清楚。压缩也是独立的后台调用，
// 同样算在跑。
//
// 轮次结束保留 done 或 error 而不是直接回到 idle：协议里这两个状态的
// 含义是「结果就绪，用户还没看」，正好对应切到别的标签页之后回来的场景。
// 用户回到窗口（FocusMsg）或发起新动作时才清成 idle。
func (m *model) syncProgramStatus() {
	busy := m.running || m.starting || m.compacting
	switch {
	case busy:
		m.programStatus.report(programStateWorking)
	case m.turnOutcome != "":
		m.programStatus.report(m.turnOutcome)
	default:
		m.programStatus.report(programStateIdle)
	}
	m.programStatus.reportProgressBar(busy)
}

// finishTurn 清理轮次级的运行状态，并在成功完成时保留总耗时。
func (m *model) finishTurn(
	turnID string,
	finishedAt time.Time,
	completed bool,
) {
	for _, current := range m.blocks {
		if current.turnID == turnID && current.streaming {
			current.streaming = false
			current.revision++
		}
	}
	if m.activeTurnID == turnID || m.activeTurnID == "" {
		m.running = false
		m.starting = false
		m.activeTurnID = ""
		if completed && !m.startedAt.IsZero() {
			if finishedAt.IsZero() {
				finishedAt = time.Now()
			}
			if finishedAt.After(m.startedAt) {
				m.completedElapsed = finishedAt.Sub(m.startedAt)
				m.completedAt = finishedAt
			} else {
				m.clearCompletedElapsed()
			}
		} else {
			m.clearCompletedElapsed()
		}
		m.resetReasoning()
	}
}

// isGoalTool 报告这个工具会改动会话目标。
func isGoalTool(name string) bool {
	return name == "create_goal" || name == "update_goal"
}

// isTodoTool 报告这个工具会改动会话清单。
func isTodoTool(name string) bool {
	return name == "todo_write"
}

// resetSessionPanels 清空只属于当前会话的固定栏内容。
//
// 清单和目标都按会话存储：切换会话时先清空，再由异步查询回填新会话的那一份。
// 只等回填会让上一个会话的内容挂在新会话上——查询失败时则一直挂着，看起来
// 像新会话继承了旧计划。
func (m *model) resetSessionPanels() {
	m.todos = nil
	m.resetPlanWindow()
	m.goal = nil
	m.goalDismissedRevision = 0
}

// applyWorkingDirectory 把界面切到新的工作目录，返回切换产生的命令。
//
// 技能目录按会话的工作目录解析，所以目录一变就先清掉上一个目录的清单再异步
// 查新的：留着旧清单，斜杠菜单会把上一个项目的技能当成本目录的候选，而回来
// 的结果又被目录校验丢掉，新目录的技能就一个也不会出现。目录变化还要重设窗口
// 标题，多个窗口并排时靠标题区分项目。
func (m *model) applyWorkingDirectory(directory string) tea.Cmd {
	if directory == "" || directory == m.workingDirectory {
		return nil
	}
	m.workingDirectory = directory
	m.gitBranch = detectGitBranch(m.ctx, directory)
	m.skills = nil
	return tea.Batch(tea.SetWindowTitle(m.windowTitle()), m.loadSkillsCommand())
}

// applyGoal 更新面板上的目标，并返回完成态需要延时收起的命令。
//
// 完成态先留在界面上展示一段时间再消失：目标做完的那一刻正是用户想看结果
// 的时候，但停久了会一直占着固定栏。已经展示过的版本不再重新弹出。
func (m *model) applyGoal(goal *egentv2.Goal) tea.Cmd {
	stamp := goalStamp(goal)
	if goal != nil && goal.GetStatus() == egentv2.GoalStatus_GOAL_STATUS_COMPLETED &&
		stamp == m.goalDismissedRevision {
		m.goal = nil
		return nil
	}
	m.goal = goal
	if goal == nil || goal.GetStatus() != egentv2.GoalStatus_GOAL_STATUS_COMPLETED {
		m.goalDismissedRevision = 0
		return nil
	}
	return tea.Tick(goalCompletedLingerTime, func(time.Time) tea.Msg {
		return goalCompletedMessage{stamp: stamp}
	})
}

// goalStamp 返回目标在界面上的版本标识：协议目标没有版本号，用更新时刻区分。
func goalStamp(goal *egentv2.Goal) int64 {
	if goal == nil {
		return 0
	}
	return timeValue(goal.GetUpdatedAt()).UnixNano()
}

// handleGoalSessionReady 应用“为建立目标而懒创建会话”的结果。
//
// 这里只接管会话和订阅，不把界面切成运行态：建目标之后是否真的在跑，
// 由 Runtime 开出的目标轮次事件决定。
func (m *model) handleGoalSessionReady(message goalSessionReadyMessage) tea.Cmd {
	oldSubscription := m.subscription
	if message.subscription != nil {
		m.subscription = message.subscription
		m.events = message.subscription.Events()
		m.eventGeneration++
		m.sessionClosed = false
	}
	if message.session.GetId() != "" {
		m.sessionID = message.session.GetId()
		m.sessionTitle = message.session.GetTitle()
		m.sessionReady = message.subscription != nil
	}
	if oldSubscription != nil && oldSubscription != m.subscription {
		oldSubscription.Close()
	}

	var wait tea.Cmd
	if m.subscription != nil {
		wait = waitForSessionEvents(m.events, m.eventGeneration)
	}
	if message.err != nil {
		m.addNotice(message.err.Error(), "goal:error")
		m.scrollTranscriptToBottom()
		return wait
	}
	linger := m.applyGoal(message.goal)
	if message.notice != "" {
		m.addNotice(message.notice, "goal:notice")
	}
	m.scrollTranscriptToBottom()
	commands := make([]tea.Cmd, 0, 3)
	if wait != nil {
		commands = append(commands, wait)
	}
	if linger != nil {
		commands = append(commands, linger)
	}
	if m.sessionID != "" {
		commands = append(commands, m.holdSessionCommand(m.sessionID))
	}
	return tea.Batch(commands...)
}

// handleSessionReady 应用懒创建会话的结果，并开始监听首轮事件。
func (m *model) handleSessionReady(message sessionReadyMessage) tea.Cmd {
	oldSubscription := m.subscription
	if message.subscription != nil {
		m.subscription = message.subscription
		m.events = message.subscription.Events()
		m.eventGeneration++
		m.sessionClosed = false
	}
	if message.session.GetId() != "" {
		m.sessionID = message.session.GetId()
		m.sessionTitle = message.session.GetTitle()
		m.sessionReady = message.subscription != nil
	}
	if message.created {
		slog.Info(
			"tui session created",
			"session_id", message.session.GetId(),
		)
	}
	if oldSubscription != nil && oldSubscription != m.subscription {
		oldSubscription.Close()
	}

	var wait tea.Cmd
	if m.subscription != nil {
		wait = waitForSessionEvents(m.events, m.eventGeneration)
	}
	if message.err != nil {
		m.running = false
		m.starting = false
		m.activeTurnID = ""
		m.startedAt = time.Time{}
		m.clearCompletedElapsed()
		m.resetReasoning()
		m.addError(message.err, "error:start-session-turn", m.debugTurnID())
		m.scrollTranscriptToBottom()
		return wait
	}

	m.running = true
	m.starting = false
	if message.turnInfo.GetId() != "" {
		m.activeTurnID = message.turnInfo.GetId()
		m.lastTurnID = message.turnInfo.GetId()
	}
	m.scrollTranscriptToBottom()
	commands := make([]tea.Cmd, 0, 3)
	if wait != nil {
		commands = append(commands, wait)
	}
	commands = append(commands, m.spinner.Tick)
	// 懒创建的会话从第一条消息开始就算"正在展示"，同样要持有。
	commands = append(commands, m.holdSessionCommand(m.sessionID))
	return tea.Batch(commands...)
}

// handleSessionClosed 记录订阅关闭原因。
func (m *model) handleSessionClosed() {
	m.sessionClosed = true
	m.events = nil
	if m.subscription != nil && m.subscription.Err() != nil {
		slog.Error(
			"tui session subscription closed",
			"session_id", m.sessionID,
			"error", m.subscription.Err(),
		)
		m.addError(m.subscription.Err(), "error:subscription", "")
	}
	for _, current := range m.blocks {
		if current.streaming {
			current.streaming = false
			current.revision++
		}
	}
	m.running = false
	m.starting = false
	m.activeTurnID = ""
	m.sessionReady = false
	m.subscription = nil
	m.resetReasoning()
	m.startedAt = time.Time{}
	m.clearCompletedElapsed()
	m.abandonQueuedBlocks("not sent")
}

// close 仅清理当前界面的订阅和终端状态，共享内核继续运行。
func (m *model) close() {
	if m.subscription != nil {
		m.subscription.Close()
	}
	m.subscription = nil
	m.events = nil
	m.sessionReady = false
	// 退出前把记录收掉，避免终端标签页残留「working」或一直转的进度条。
	// 进度条要单独清：状态上报不隐含进度条状态，终端会各自记住。
	m.programStatus.report(programStateIdle)
	m.programStatus.reportProgressBar(false)
}

// handleTurnStarted 处理异步启动轮次的结果。
func (m *model) handleTurnStarted(message turnStartedMessage) {
	if message.err != nil {
		slog.Error(
			"tui start turn failed",
			"session_id", m.sessionID,
			"error", message.err,
		)
		m.starting = false
		m.running = false
		m.resetReasoning()
		if m.lockIfOccupied(message.err) {
			m.addNotice(textSessionOccupiedNotice, "notice:session-occupied")
			return
		}
		m.addError(message.err, "error:start-turn", m.debugTurnID())
		return
	}
	m.starting = false
	m.running = true
	if message.turnInfo.GetId() != "" {
		m.activeTurnID = message.turnInfo.GetId()
		m.lastTurnID = message.turnInfo.GetId()
	}
}

// handleActionDone 处理注入、排队或取消动作的结果。
//
// 返回非空命令表示动作结束后需要顺带启动的新轮次。
func (m *model) handleActionDone(message actionDoneMessage) tea.Cmd {
	if message.err != nil {
		slog.Error(
			"tui turn action failed",
			"session_id", m.sessionID,
			"turn_id", message.turnID,
			"action", message.kind,
			"error", message.err,
		)
		if message.kind == actionQueue && m.queuedCount > 0 {
			m.queuedCount--
			m.markLastQueuedBlock("queue failed")
		}
		if message.kind == actionInterject {
			m.failPendingSteers(message.turnID)
		}
		if m.lockIfOccupied(message.err) {
			m.addNotice(textSessionOccupiedNotice, "notice:session-occupied")
			return nil
		}
		m.addError(message.err, fmt.Sprintf(
			"error:action:%s:%d",
			message.turnID,
			time.Now().UnixNano(),
		), message.turnID)
		return nil
	}
	if message.kind == actionCancel {
		m.running = false
		m.starting = false
		m.activeTurnID = ""
		m.turnOutcome = ""
		m.resetReasoning()
		m.abandonQueuedBlocks("not sent")
		m.addNotice(textInterrupted, "notice:cancel:"+message.turnID)
		// 取消后收件箱里的插话会被丢弃，直接顺着开一个新轮次。
		return m.resubmitPendingSteers()
	}
	return nil
}

// addPendingSteer 记录一条已发送但尚未确认插入的输入。
func (m *model) addPendingSteer(
	display string,
	text string,
	images []*egentv2.Attachment,
) {
	m.pendingSteers = append(m.pendingSteers, pendingSteer{
		display: display,
		text:    text,
		images:  append([]*egentv2.Attachment(nil), images...),
		turnID:  m.activeTurnID,
	})
}

// commitPendingSteer 把指定轮次最早的一条待插入输入落成普通用户块。
func (m *model) commitPendingSteer(turnID string) {
	for index, pending := range m.pendingSteers {
		if pending.failed {
			continue
		}
		// 标识缺失时按先入先出认领，避免启动瞬间的插话永远停在待插入。
		if turnID != "" && pending.turnID != "" && pending.turnID != turnID {
			continue
		}
		m.pendingSteers = append(
			m.pendingSteers[:index], m.pendingSteers[index+1:]...,
		)
		m.addUserBlock(pending.display, "")
		m.scrollTranscriptToBottom()
		return
	}
}

// commitPendingSteersExcept 在轮次开始时提交属于更早轮次的待插入输入。
func (m *model) commitPendingSteersExcept(turnID string) {
	remaining := make([]pendingSteer, 0, len(m.pendingSteers))
	committed := false
	for _, pending := range m.pendingSteers {
		if pending.failed || pending.turnID == turnID {
			remaining = append(remaining, pending)
			continue
		}
		m.addUserBlock(pending.display, "")
		committed = true
	}
	m.pendingSteers = remaining
	if committed {
		m.scrollTranscriptToBottom()
	}
}

// failPendingSteers 把指定轮次的待插入输入标记为未插入。
func (m *model) failPendingSteers(turnID string) {
	for index := range m.pendingSteers {
		if turnID == "" || m.pendingSteers[index].turnID == turnID {
			m.pendingSteers[index].failed = true
		}
	}
}

// resubmitPendingSteers 在没有运行中轮次时用未插入的输入开启新轮次。
func (m *model) resubmitPendingSteers() tea.Cmd {
	if len(m.pendingSteers) == 0 || m.running || m.starting {
		return nil
	}
	texts := make([]string, 0, len(m.pendingSteers))
	images := make([]*egentv2.Attachment, 0, len(m.pendingSteers))
	for _, pending := range m.pendingSteers {
		if pending.text != "" {
			texts = append(texts, pending.text)
		}
		images = append(images, pending.images...)
	}
	if len(texts) == 0 && len(images) == 0 {
		m.pendingSteers = nil
		return nil
	}

	text := strings.Join(texts, "\n\n")
	m.running = true
	m.starting = true
	m.startedAt = time.Now()
	m.turnOutcome = ""
	m.resetReasoning()
	if !m.sessionReady {
		return m.startSessionTurnCommand(text, images)
	}
	return tea.Batch(
		m.startTurnCommand(text, images),
		m.spinner.Tick,
	)
}

// handleImagePasted 应用剪贴板图片处理结果。
func (m *model) handleImagePasted(message imagePastedMessage) {
	if message.generation != m.imageGeneration {
		return
	}
	taskCount := max(1, message.taskCount)
	if m.imageTasks >= taskCount {
		m.imageTasks -= taskCount
	} else {
		m.imageTasks = 0
	}
	if message.err != nil {
		if errors.Is(message.err, errClipboardImageUnavailable) {
			m.addNotice(textClipboardEmpty, "notice:clipboard-empty")
			return
		}
		if m.ctx.Err() != nil {
			return
		}
		m.addError(
			message.err,
			fmt.Sprintf("error:image-paste:%d", time.Now().UnixNano()),
			m.debugTurnID(),
		)
		return
	}
	for _, image := range message.images {
		if attachmentURL(image) != "" {
			m.insertImageReference(image)
		}
	}
	m.scrollTranscriptToBottom()
}

// handleClipboardTextPasted 把没有图片时的剪贴板文本插入输入框。
func (m *model) handleClipboardTextPasted(message clipboardTextPastedMessage) {
	if message.generation != m.imageGeneration {
		return
	}
	if m.imageTasks > 0 {
		m.imageTasks--
	}
	if message.err != nil {
		m.addNotice(message.err.Error(), "notice:clipboard-text")
		return
	}
	if message.text == "" {
		return
	}
	m.composer.InsertString(message.text)
	m.resetInputHistoryNavigation()
	m.syncSlashMenu()
	m.scrollTranscriptToBottom()
}

// activateQueuedBlocks 把已经进入新轮次的排队消息改回普通输入状态。
func (m *model) activateQueuedBlocks() {
	for index := len(m.blocks) - 1; index >= 0; index-- {
		current := m.blocks[index]
		if current.kind == blockUser && current.meta == "queued" {
			current.meta = ""
			current.revision++
		}
	}
	m.queuedCount = 0
}

// abandonQueuedBlocks 标记未有机会执行的排队输入并清理计数。
func (m *model) abandonQueuedBlocks(reason string) {
	for index := len(m.blocks) - 1; index >= 0; index-- {
		current := m.blocks[index]
		if current.kind == blockUser && current.meta == "queued" {
			current.meta = reason
			current.revision++
		}
	}
	m.queuedCount = 0
}

// markLastQueuedBlock 标记最近一条排队输入的动作结果。
func (m *model) markLastQueuedBlock(reason string) {
	for index := len(m.blocks) - 1; index >= 0; index-- {
		current := m.blocks[index]
		if current.kind == blockUser && current.meta == "queued" {
			current.meta = reason
			current.revision++
			return
		}
	}
}

// addUserBlock 添加用户输入块。
func (m *model) addUserBlock(text string, meta string) {
	m.nextBlockID++
	m.addBlock(&block{
		key:      fmt.Sprintf("user:%d", m.nextBlockID),
		kind:     blockUser,
		text:     text,
		meta:     meta,
		revision: 1,
	})
}

// addNotice 添加不会打断正文的系统提示。
//
// 同一个 key 的状态提示只在它仍是 transcript 最后一块时原地更新，让
// 「正在执行…」能被结果直接替换掉。一旦后面又产生了新内容，旧提示就
// 已经滚出视口，原地改写等于没有反馈；这时摘掉旧块再追加到末尾。
func (m *model) addNotice(text string, key string) {
	if existing := m.findBlock(key); existing != nil {
		if len(m.blocks) > 0 && m.blocks[len(m.blocks)-1] == existing {
			existing.text = text
			existing.revision++
			return
		}
		m.removeBlock(existing)
	}
	m.addBlock(&block{
		key:      key,
		kind:     blockNotice,
		text:     text,
		revision: 1,
	})
}

// removeBlock 从 transcript 中摘掉指定块并清理索引。
func (m *model) removeBlock(target *block) {
	if target == nil {
		return
	}
	for index, current := range m.blocks {
		if current == target {
			m.blocks = append(m.blocks[:index], m.blocks[index+1:]...)
			break
		}
	}
	if m.blockIndex != nil && m.blockIndex[target.key] == target {
		delete(m.blockIndex, target.key)
	}
}

// addError 添加错误块，并记录错误所属轮次。
func (m *model) addError(err error, key string, turnID string) {
	if err == nil {
		return
	}
	text := err.Error()
	if existing := m.findBlock(key); existing != nil {
		existing.text = text
		if turnID != "" {
			existing.turnID = turnID
		}
		existing.revision++
		return
	}
	m.addBlock(&block{
		key:      key,
		kind:     blockError,
		text:     text,
		turnID:   turnID,
		revision: 1,
	})
}

// debugTurnID 返回帮助面板和启动失败错误展示的最近轮次标识。
func (m *model) debugTurnID() string {
	if m.activeTurnID != "" {
		return m.activeTurnID
	}
	return m.lastTurnID
}

// appendTextBlock 查找或创建流式文本块并追加内容。
func (m *model) appendTextBlock(
	key string,
	kind blockKind,
	turnID string,
	stepIndex int,
	value string,
) *block {
	current := m.findBlock(key)
	if current == nil {
		current = &block{
			key:       key,
			kind:      kind,
			turnID:    turnID,
			stepIndex: stepIndex,
		}
		m.addBlock(current)
	}
	current.text += value
	current.streaming = true
	current.revision++
	return current
}

// toolBlockKey 返回一次工具调用的显示块标识。
func toolBlockKey(turnID string, callID string) string {
	return fmt.Sprintf("tool:%s:%s", turnID, callID)
}

// ensureToolBlock 查找或创建一次工具活动块。
func (m *model) ensureToolBlock(
	turnID string,
	call *egentv2.ToolCall,
) *block {
	key := toolBlockKey(turnID, call.GetCallId())
	arguments := json.RawMessage(call.GetArgumentsJson())
	current := m.findBlock(key)
	if current == nil {
		current = &block{
			key:           key,
			kind:          blockTool,
			turnID:        turnID,
			toolName:      call.GetName(),
			toolArguments: append(json.RawMessage(nil), arguments...),
			running:       true,
		}
		m.addBlock(current)
	} else {
		current.toolName = call.GetName()
		current.toolArguments = append(json.RawMessage(nil), arguments...)
	}
	return current
}

// findBlock 按 key 查找 transcript 块。
func (m *model) findBlock(key string) *block {
	if m.blockIndex == nil {
		return nil
	}
	return m.blockIndex[key]
}

// addBlock 追加 transcript 块并建立索引。
func (m *model) addBlock(value *block) {
	m.blockAdds++
	m.blocks = append(m.blocks, value)
	if m.blockIndex == nil {
		m.blockIndex = make(map[string]*block)
	}
	m.blockIndex[value.key] = value
	m.trimBlocks()
}

// trimBlocks 丢弃超出展示上限的最旧块。
//
// 这里裁的是界面窗口，不是会话历史：Runtime 与持久化层不受影响，滚动到底部
// 之前的旧内容只是不再显示。
func (m *model) trimBlocks() {
	excess := len(m.blocks) - maxTranscriptBlocks
	if excess <= 0 {
		return
	}
	for _, dropped := range m.blocks[:excess] {
		if dropped == nil {
			continue
		}
		if m.blockIndex[dropped.key] == dropped {
			delete(m.blockIndex, dropped.key)
		}
	}
	m.blocks = append(m.blocks[:0], m.blocks[excess:]...)
}

// invalidateBlocks 清空所有 transcript 渲染缓存。
func (m *model) invalidateBlocks() {
	for _, current := range m.blocks {
		current.cached = ""
		current.cachedRevision = 0
		current.cachedWidth = 0
		current.markdownPrefix = ""
		current.markdownPrefixRendered = ""
	}
}

// relayout 根据终端尺寸更新视口、固定栏和 composer。
func (m *model) relayout() {
	// 每次重排都顺带同步一次终端状态，状态未变化时不会重复写序列。
	m.syncProgramStatus()
	if m.width <= 0 || m.height <= 0 {
		return
	}
	_, _, composerWidth := composerLayout(m.width)
	m.composer.SetWidth(composerWidth)

	contentWidth := max(20, m.width-2)
	markdownWidth := max(20, contentWidth-2)
	if m.markdownWidth != markdownWidth {
		m.markdown = newMarkdownRenderer(markdownWidth, m.theme)
		m.markdownWidth = markdownWidth
		m.invalidateBlocks()
		m.transcriptVersion = 0
	}

	// 固定栏每帧都要重画（状态行动画、耗时在变），但只有几行；视口高度
	// 按它的实际行数扣掉，保证整屏不超高度。
	//
	// 高度会随固定栏行数变化（状态行出现/消失、提示行进出），所以「是否
	// 跟随底部」要用改动前的几何判断：用新高度判断会把跟随误判成「用户
	// 正在翻历史」，界面会一下跳到历史顶部。
	m.scrollToBottom = m.scrollToBottom || m.viewport.AtBottom()
	chrome, rows := m.chromeLayout()
	m.chrome = chrome
	m.viewport.Width = m.width
	m.viewport.Height = rows
	m.refreshViewport()
}

// refreshViewport 更新可滚动内容，并在原本位于底部时继续跟随。
//
// transcript 没有变化时直接跳过重建和 SetContent：心跳、状态行动画和滚动
// 都不该让整段历史重新拼接、量宽和切行。
func (m *model) refreshViewport() {
	forceBottom := m.scrollToBottom
	atBottom := m.viewport.AtBottom()
	if signature := m.contentSignature(); signature != m.transcriptVersion {
		m.transcript = m.scrollContentView()
		m.viewport.SetContent(m.transcript)
		m.transcriptVersion = signature
	}
	if atBottom || forceBottom || m.viewport.TotalLineCount() == 0 {
		m.viewport.GotoBottom()
	}
	m.scrollToBottom = false
}

// contentSignature 返回滚动内容的指纹：宽度、累计追加块数和每块的内容版本。
//
// 块内改动都会让 revision 递增，宽度变化会改变排版，追加块会改变累计计数。
// 累计计数不能用当前块数替代：块数会停在上限，追加与丢弃在同一帧里互相
// 抵消，指纹不变就把新块吞掉了。
func (m *model) contentSignature() int64 {
	signature := int64(m.width)*1_000_003 + m.blockAdds*1_000_033
	for _, current := range m.blocks {
		signature += int64(current.revision)
	}
	return signature
}
