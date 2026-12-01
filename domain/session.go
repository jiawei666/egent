package domain

import "time"

// Session 描述一段可持续追加消息的独立对话。
type Session struct {
	// ID 是会话的唯一标识。
	ID string
	// Title 是面向用户的会话标题。
	Title string
	// ParentSessionID 是创建子 Agent 会话时的父会话标识，普通会话为空。
	ParentSessionID string
	// InitialInstruction 是该会话固定的基础系统指令。
	InitialInstruction string
	// TurnCount 是已经分配的轮次数量，用于生成单调递增的轮次序号。
	TurnCount uint64
	// CreatedAt 是会话创建时间。
	CreatedAt time.Time
	// UpdatedAt 是会话最后更新时间。
	UpdatedAt time.Time
}
