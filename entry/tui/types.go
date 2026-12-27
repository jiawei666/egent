package tui

import (
	"encoding/json"
	"time"

	rpc "github.com/jiawei666/egent/entry/client"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

const (
	// compactToolOutputLines 是工具成功输出保留的展示行数。
	compactToolOutputLines = 8
	// quitConfirmWindow 是第二次 ctrl+c 确认退出的等待时间。
	quitConfirmWindow = 3 * time.Second
	// submitDelay 是 Enter 提交前的等待时间。
	//
	// 终端把一次粘贴写进来时会分成好几段，段与段之间就是换行。等这么一小段
	// 时间再提交，期间还有文字进来就说明那是粘贴里的换行，而不是用户要发送。
	// 时间要短到感觉不出延迟，又要长过一段粘贴内部的分段间隔。
	submitDelay = 40 * time.Millisecond
	// pasteStreamWindow 是「还在粘贴」的记忆时长。
	//
	// 一旦发现某个换行后面紧跟着文字（说明刚才那个换行是粘贴里的），接下来
	// 这么长时间内的 Enter 都按粘贴换行处理：分段写入的粘贴最后常常正好以
	// 一个单独的换行收尾，那个换行不能被当成发送。真人打字不会触发这段记忆，
	// 所以打字后按 Enter 仍然是立刻发送。
	pasteStreamWindow = 400 * time.Millisecond
	// errorToolOutputLines 是工具失败输出保留的展示行数，报错信息更值得看。
	errorToolOutputLines = 12
	// diffPreviewLines 是单个文件 diff 保留的行数。
	diffPreviewLines = 10
	// diffPreviewTotalLines 是一次工具调用里所有 diff 合计保留的行数。
	diffPreviewTotalLines = 20
	// diffRightGap 是 diff 色块右侧保留的空白列数。
	diffRightGap = 8
	// textToolGroupIndent 是批次内工具行的缩进。
	textToolGroupIndent = "   "
	// textToolRowLeftInset 是工具活动行左侧保留的空白列数。
	textToolRowLeftInset = 0
	// textToolRowRightInset 是工具活动行右侧保留的空白列数。
	textToolRowRightInset = 1
	// textToolGlyphWidth 是调用行状态字形加一个空格占的列数。
	textToolGlyphWidth = 2
	// textToolBodyInset 是工具结果正文左侧保留的空白列数。
	//
	// 除调用行的左留白和字形占位外再让一格，正文因此比签名首字符更靠右；
	// 只按纯空白列数对齐会让结果反而停在签名左边，看起来没缩进。
	textToolBodyInset = textToolRowLeftInset + textToolGlyphWidth + 1
	// textToolBodyRightInset 是工具结果正文右侧保留的空白列数，比调用行多一格。
	textToolBodyRightInset = textToolRowRightInset + 1
	// textToolBodyInsetMinWidth 是允许正文额外缩进的最小终端宽度。
	//
	// 更窄时退回引入缩进前的两格：44 列终端上多让的几格会明显挤掉 diff 和
	// 日志的内容宽度，把单词拆到两行。
	textToolBodyInsetMinWidth = 60
	// textToolNarrowBodyInset 是窄终端下结果正文左侧的留白列数。
	textToolNarrowBodyInset = textToolBodyInset - 2
	// textToolDoneGlyph 是工具成功的状态字形。
	textToolDoneGlyph = "•"
	// textToolErrorGlyph 是工具失败的状态字形。
	textToolErrorGlyph = "✗"
	// textToolRunningGlyph 是工具运行中的状态字形。
	textToolRunningGlyph = "•"
	// maxComposerLines 是底部输入框自动增长的最大显示行数。
	maxComposerLines = 10
	// maxInputHistory 是输入框保留的历史输入条数。
	maxInputHistory = 100
	// maxTranscriptBlocks 是 TUI 在内存和界面上保留的最大 transcript 块数。
	//
	// 只限制展示窗口：Runtime 与 SQLite 保留完整历史。超出后丢弃最旧的块，
	// 避免每帧重建整段 transcript 的成本随对话线性增长（实测 400 块约 16 ms/帧）。
	maxTranscriptBlocks = 400
)

// blockKind 标识 transcript 中一个块的类型。
type blockKind int

const (
	// blockUser 表示直接用户输入。
	blockUser blockKind = iota
	// blockAssistant 表示助手正文。
	blockAssistant
	// blockTool 表示一次工具活动。
	blockTool
	// blockNotice 表示系统提示或上下文压缩事件。
	blockNotice
	// blockError 表示错误信息。
	blockError
)

// block 是 transcript 中可增量更新的显示单元。
type block struct {
	// key 是块在会话 UI 内的稳定标识。
	key string
	// kind 是块类型。
	kind blockKind
	// text 是正文或摘要内容。
	text string
	// meta 是用户输入等块附带的短标签。
	meta string
	// turnID 是块所属轮次标识。
	turnID string
	// stepIndex 是块所属步骤序号。
	stepIndex int
	// streaming 表示该块仍可能继续增长。
	streaming bool
	// final 表示该助手块是轮次的最终回复。
	final bool
	// startedAt 是工具或轮次开始时间。
	startedAt time.Time
	// finishedAt 是工具或轮次结束时间。
	finishedAt time.Time
	// toolName 是工具名称。
	toolName string
	// toolArguments 是工具原始参数。
	toolArguments json.RawMessage
	// toolResult 是工具执行结果。
	toolResult *egentv2.ToolResult
	// running 表示工具仍在执行。
	running bool
	// revision 在内容变化时递增，用于渲染缓存。
	revision int
	// cached 是最近一次渲染结果。
	cached string
	// cachedRevision 是缓存对应的 revision。
	cachedRevision int
	// cachedWidth 是缓存对应的终端宽度。
	cachedWidth int
	// cachedGroupSize 是缓存对应的批次规模。
	cachedGroupSize int
	// cachedGroupIndex 是缓存对应的批次位置。
	cachedGroupIndex int
	// markdownPrefix 是流式正文里已经定稿渲染过的那段源文本。
	markdownPrefix string
	// markdownPrefixRendered 是 markdownPrefix 对应的渲染结果。
	markdownPrefixRendered string
}

// maxPendingSteerLines 是输入框上方最多展示的待插入输入条数。
const maxPendingSteerLines = 3

// pendingSteer 是一条已发送但尚未确认插入的用户输入。
type pendingSteer struct {
	// display 是恢复成普通用户块时展示的原始输入。
	display string
	// text 是发送给模型的正文。
	text string
	// images 是随消息发送的图片。
	images []*egentv2.Attachment
	// turnID 是发送时所属的轮次标识。
	turnID string
	// failed 表示注入失败，需要重新发送。
	failed bool
}

// sessionEventMessage 是 Bubble Tea 收到的一批会话事件。
type sessionEventMessage struct {
	// generation 是事件所属的本地订阅代次，用于丢弃切换会话前的旧事件。
	generation uint64
	// events 是本次批量消费的会话事件，保持 Runtime 投递顺序。
	events []*egentv2.SessionEvent
}

// goalLoadedMessage 是当前会话目标的异步查询结果。
type goalLoadedMessage struct {
	// generation 是发起查询时的会话代次，用于丢弃切换会话前的旧结果。
	generation uint64
	// goal 是查询到的目标，没有目标时为 nil。
	goal *egentv2.Goal
	// err 是查询失败原因；失败时保留上一次已知的目标。
	err error
	// notice 是操作成功后要追加的提示；为空表示这次读取没有附带提示。
	notice string
	// report 表示这次读取由用户显式发起（/goal），没有目标时要回一句说明；
	// 后台刷新读不到目标则静默，否则每一步结束都会往 transcript 里塞一行。
	report bool
}

// todoLoadedMessage 是当前会话清单的异步查询结果。
type todoLoadedMessage struct {
	// generation 是发起查询时的会话代次，用于丢弃切换会话前的旧结果。
	generation uint64
	// todos 是查询到的清单条目。
	todos []*egentv2.TodoItem
	// err 是查询失败原因；失败时保留上一次已知的清单。
	err error
}

// goalCompletedMessage 表示完成态的目标已经展示够久，可以收起面板。
type goalCompletedMessage struct {
	// stamp 是触发收起的那个目标标识（更新时刻），新目标出现时不受影响。
	stamp int64
}

// goalSessionReadyMessage 是 /goal 为建立目标而懒创建会话时的结果。
//
// 目标挂在会话上，所以还没有会话时这条命令必须先建一个；其余 goal 动作
// 都针对已有目标，没有会话就是没有目标。
type goalSessionReadyMessage struct {
	// session 是新建的会话。
	session *egentv2.Session
	// subscription 是新会话的事件订阅，用于接收目标轮次的事件。
	subscription rpc.EventStream
	// goal 是命令产生的目标，失败时为 nil。
	goal *egentv2.Goal
	// notice 是操作成功后要追加的提示。
	notice string
	// err 是建会话、订阅或建目标失败的原因。
	err error
}

// sessionClosedMessage 表示会话事件订阅已经关闭。
type sessionClosedMessage struct {
	// generation 是关闭事件所属的本地订阅代次。
	generation uint64
}

// switcherLoadedMessage 是会话切换器的异步加载结果。
type switcherLoadedMessage struct {
	// entries 是本进程视角的会话列表，按最近更新时间倒序。
	entries []*egentv2.SessionSummary
	// err 是加载失败原因。
	err error
}

// switcherRefreshMessage 触发切换器重新读取会话状态。
type switcherRefreshMessage struct{}

// sessionHoldMessage 是取得会话持有的异步结果。
type sessionHoldMessage struct {
	// takeover 表示用户主动接管。
	takeover bool
	// sessionID 是目标会话标识。
	sessionID string
	// err 是操作失败原因。
	err error
}

// switcherClosedMessage 是切换器关闭一个会话的结果。
type switcherClosedMessage struct {
	// sessionID 是被关闭的会话标识。
	sessionID string
	// title 是被关闭会话的标题，用于提示文案。
	title string
	// err 是关闭失败原因。
	err error
}

// switcherNoticeExpiredMessage 表示切换器的临时提示已经到展示时间。
type switcherNoticeExpiredMessage struct {
	// seq 是提示的序号，用于丢弃被新提示取代的到期消息。
	seq int
}

// quitConfirmExpiredMessage 表示等待第二次 ctrl+c 的时间窗口已经过期。
type quitConfirmExpiredMessage struct {
	// seq 是发起退出确认时的序号，用于丢弃被新按键取代的到期消息。
	seq uint64
}

// occupancyLoadedMessage 是当前会话占用状态的检查结果。
type occupancyLoadedMessage struct {
	// sessionID 防止切换会话后应用旧结果。
	sessionID string
	// occupancy 是其他进程的占用情况。
	occupancy egentv2.Occupancy
	// err 是检查失败原因。
	err error
}

// compactionDoneMessage 是主动压缩上下文的异步结果。
type compactionDoneMessage struct {
	// compaction 是本次生成的检查点；为空表示历史已在目标范围内。
	compaction *egentv2.Compaction
	// err 是压缩失败原因。
	err error
}

// sessionReadyMessage 是懒创建会话、建立订阅并启动首轮后的结果。
type sessionReadyMessage struct {
	// session 是已创建或已存在的会话。
	session *egentv2.Session
	// subscription 是启动首轮后用于接收轮次事件的订阅。
	subscription rpc.EventStream
	// turnInfo 是首轮启动成功后返回的轮次身份信息。
	turnInfo *egentv2.Turn
	// created 表示本次操作新建了会话。
	created bool
	// err 是创建、订阅或启动首轮的失败原因。
	err error
}

// sessionResumedMessage 是会话切换结果。
type sessionResumedMessage struct {
	// snapshot 是会话元数据。
	snapshot *egentv2.SessionSnapshot
	// messages 是用于重绘的原始消息。
	messages []*egentv2.Message
	// subscription 是切换后的会话事件订阅。
	subscription rpc.EventStream
	// entry 是被切换会话在列表中的轮次状态。
	entry *egentv2.SessionSummary
	// err 是切换失败原因。
	err error
}

// skillsLoadedMessage 是工作目录技能目录的异步查询结果。
type skillsLoadedMessage struct {
	// workingDirectory 是发起查询时的工作目录，用于丢弃切换会话前的旧结果。
	workingDirectory string
	// skills 是查询到的技能目录。
	skills []*egentv2.SkillInfo
	// err 是查询失败原因；失败时保留旧目录。
	err error
}

// mcpLoadedMessage 是后台 MCP 加载的结束通知。
type mcpLoadedMessage struct {
	// result 是加载结果。
	result rpc.MCPLoadResult
}

// mcpStatusExpiredMessage 表示 MCP 启动状态的展示时间已到。
type mcpStatusExpiredMessage struct{}

// turnStartedMessage 是异步启动轮次的结果。
type turnStartedMessage struct {
	// turnInfo 是已启动轮次的身份信息。
	turnInfo *egentv2.Turn
	// err 是启动失败原因。
	err error
}

// actionKind 标识一次异步 Runtime 动作。
type actionKind int

const (
	// actionInterject 表示向当前轮次注入输入。
	actionInterject actionKind = iota
	// actionQueue 表示排队到后续轮次。
	actionQueue
	// actionCancel 表示取消当前轮次。
	actionCancel
)

// String 返回动作在日志中的稳定名称。
func (kind actionKind) String() string {
	switch kind {
	case actionInterject:
		return "interject"
	case actionQueue:
		return "queue"
	case actionCancel:
		return "cancel"
	default:
		return "unknown"
	}
}

// actionDoneMessage 是异步 Runtime 动作的结果。
type actionDoneMessage struct {
	// kind 是动作类型。
	kind actionKind
	// turnID 是动作目标轮次。
	turnID string
	// err 是动作失败原因。
	err error
}

// imagePastedMessage 是剪贴板图片处理完成的结果。
type imagePastedMessage struct {
	// generation 是发起读取时的输入代次。
	generation uint64
	// images 是处理完成、等待附加到输入框的图片分段。
	images []*egentv2.Attachment
	// taskCount 是本次完成消息对应的图片任务数量。
	taskCount int
	// err 是读取剪贴板或处理图片的失败原因。
	err error
}

// clipboardTextPastedMessage 是没有图片时从剪贴板读取文本的结果。
type clipboardTextPastedMessage struct {
	// generation 是发起读取时的输入代次。
	generation uint64
	// text 是要插入输入框的文本。
	text string
	// err 是读取剪贴板的失败原因。
	err error
}
