package domain

import "time"

// AgentType 标识会话使用的 Agent 类型。
type AgentType string

const (
	// AgentTypeMain 是直接面向用户的会话 Agent。
	AgentTypeMain AgentType = "main"
	// AgentTypeSub 是由主 Agent 委托任务时使用的子会话 Agent。
	AgentTypeSub AgentType = "sub"
)

// Session 描述一段可持续追加消息的独立对话。
type Session struct {
	// ID 是会话的唯一标识。
	ID string
	// Title 是面向用户的会话标题。
	Title string
	// WorkingDir 是创建会话时的工作目录快照；会话列表按它分组成项目。
	// 只用于界面分组和新建会话的默认目录，不参与模型请求。
	WorkingDir string
	// ParentSessionID 是创建子 Agent 会话时的父会话标识，普通会话为空。
	ParentSessionID string
	// AgentType 是会话绑定的 Agent 类型；恢复会话时使用该值选择执行配置。
	AgentType AgentType
	// ToolRefs 是按模型请求顺序保存的函数工具引用。
	ToolRefs []ToolRef
	// InitialInstruction 是该会话固定的基础系统指令。
	InitialInstruction string
	// TurnCount 是已经分配的轮次数量，用于生成单调递增的轮次序号。
	TurnCount uint64
	// ContextAnchor 是最近一次真实模型请求覆盖到的历史位置和实际用量。
	ContextAnchor ContextAnchor
	// ClosedAt 是子 Agent 会话被关闭的时间；零值表示会话仍然可用。
	ClosedAt time.Time
	// CreatedAt 是会话创建时间。
	CreatedAt time.Time
	// UpdatedAt 是会话最后更新时间。
	UpdatedAt time.Time
}

// SessionLease 记录某个进程对会话的占用。
//
// 占用有两个来源：轮次正在执行，或进程正在展示该会话（TUI 选中）。占用不
// 限制其他进程读取会话历史；心跳过期后视为持有者已经退出，可以被其他进程
// 接管。
type SessionLease struct {
	// SessionID 是被占用的会话标识。
	SessionID string
	// Owner 是占用者的实例标识，进程重启后重新生成。
	Owner string
	// PID 是占用者的操作系统进程号，仅用于界面提示。
	PID int
	// AcquiredAt 是取得占用的时间。
	AcquiredAt time.Time
	// HeartbeatAt 是最近一次心跳时间。
	HeartbeatAt time.Time
}
