package tui

import (
	"encoding/json"
	"time"

	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

const (
	// compactToolOutputLines 是 compact 视图中普通工具结果的预览行数。
	compactToolOutputLines = 3
	// diffPreviewLines 是 compact 视图中 diff 的预览行数。
	diffPreviewLines = 3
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
	toolResult *domain.ToolResult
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
	images []domain.ImagePart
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
	events []runtime.SessionEvent
}

// sessionClosedMessage 表示会话事件订阅已经关闭。
type sessionClosedMessage struct {
	// generation 是关闭事件所属的本地订阅代次。
	generation uint64
}

// sessionsLoadedMessage 是历史会话列表的异步加载结果。
type sessionsLoadedMessage struct {
	// sessions 是最近更新的历史会话。
	sessions []domain.Session
	// entries 是子代理树加载结果，tree 为 true 时使用。
	entries []runtime.SessionEntry
	// tree 表示本次加载的是子代理树而不是普通历史会话。
	tree bool
	// err 是加载失败原因。
	err error
}

// subagentRefreshMessage 触发子代理列表的下一次状态刷新。
type subagentRefreshMessage struct{}

// compactionDoneMessage 是主动压缩上下文的异步结果。
type compactionDoneMessage struct {
	// compaction 是本次生成的检查点；为空表示历史已在目标范围内。
	compaction *domain.ContextCompaction
	// err 是压缩失败原因。
	err error
}

// sessionReadyMessage 是懒创建会话、建立订阅并启动首轮后的结果。
type sessionReadyMessage struct {
	// session 是已创建或已存在的会话。
	session domain.Session
	// subscription 是启动首轮后用于接收轮次事件的订阅。
	subscription *runtime.SessionSubscription
	// handle 是首轮启动成功后返回的轮次句柄。
	handle *runtime.TurnHandle
	// created 表示本次操作新建了会话。
	created bool
	// err 是创建、订阅或启动首轮的失败原因。
	err error
}

// sessionResumedMessage 是历史会话恢复结果。
type sessionResumedMessage struct {
	// snapshot 是会话元数据和用于重绘的原始消息。
	snapshot runtime.SessionSnapshot
	// subscription 是恢复后的会话事件订阅。
	subscription *runtime.SessionSubscription
	// err 是恢复失败原因。
	err error
}

// mcpLoadedMessage 是后台 MCP 加载的结束通知。
type mcpLoadedMessage struct {
	// result 是加载结果。
	result MCPLoadResult
}

// mcpStatusExpiredMessage 表示 MCP 启动状态的展示时间已到。
type mcpStatusExpiredMessage struct{}

// turnStartedMessage 是异步启动轮次的结果。
type turnStartedMessage struct {
	// handle 是已启动的轮次句柄。
	handle *runtime.TurnHandle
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
	images []domain.ImagePart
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
