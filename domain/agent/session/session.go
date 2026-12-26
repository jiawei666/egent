// Package session 维护会话聚合：跨轮次的工作身份、目标与工具引用。
package session

import (
	"time"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// AgentType 标识会话使用的 Agent 类型。
type AgentType string

const (
	// AgentTypeMain 是直接面向用户的会话 Agent。
	AgentTypeMain AgentType = "main"
	// AgentTypeSub 是由主 Agent 委托任务时使用的子会话 Agent。
	AgentTypeSub AgentType = "sub"
)

// Session 是智能体跨轮次持续工作的实例，管理轮次接受资格和会话目标。
type Session struct {
	// ID 是会话的唯一标识。
	ID string
	// Goal 是处理目标时按需读取的当前目标，会话元数据查询不加载它。
	Goal *Goal
	// Title 是面向用户的会话标题。
	Title string
	// WorkingDir 是创建会话时的工作目录快照；会话列表按它分组成项目。
	// 工具执行时用它解析相对路径。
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
	ContextAnchor modelcontext.ContextAnchor
	// ClosedAt 是子 Agent 会话被关闭的时间；零值表示会话仍然可用。
	ClosedAt time.Time
	// CreatedAt 是会话创建时间。
	CreatedAt time.Time
	// UpdatedAt 是会话最后更新时间。
	UpdatedAt time.Time
}

// IsOpen 报告会话能否继续接受轮次。关闭后仍可查询历史。
func (s Session) IsOpen() bool {
	return s.ClosedAt.IsZero()
}

// Close 记录首次关闭时间，重复关闭保留原时间。
func (s *Session) Close(at time.Time) {
	if s.IsOpen() {
		s.ClosedAt = at
	}
}

// SessionSnapshot 是恢复界面历史所需的会话事实和原始消息。
type SessionSnapshot struct {
	// Session 是持久化的会话元数据。
	Session Session
	// Messages 是按持久化序号排列的原始消息，不应用压缩后的可见范围。
	Messages []convmessage.Message
	// Occupancy 表示会话是否正被其他进程的轮次占用。
	Occupancy SessionOccupancy
}

// SessionOccupancy 描述会话是否正被另一个进程占用。
type SessionOccupancy struct {
	// Held 表示占用存在且属于其他进程，本进程不能在这里启动轮次。
	Held bool
	// Local 表示占用属于本进程：可以继续使用，但别的进程不能启动轮次。
	Local bool
	// PID 是占用进程的操作系统进程号；未知时为零。
	PID int
}

// TreeRoot 返回会话树使用的根会话。
//
// 当前架构只有 main/sub 两层：当前是子会话且父会话存在时向上取一层；父会话读不到
// 时把当前会话当作根，避免整棵树不可用。根即使已经关闭也保留，界面要能切回去。
func TreeRoot(current Session, parent *Session) Session {
	if current.ParentSessionID != "" && parent != nil {
		return *parent
	}
	return current
}
