// Package message 维护消息实体与内容分段值对象。
package message

import (
	"time"
)

// Role 表示消息在模型对话协议中的角色。
type Role string

const (
	// RoleSystem 表示系统指令。
	RoleSystem Role = "system"
	// RoleUser 表示用户输入。
	RoleUser Role = "user"
	// RoleAssistant 表示助手输出。
	RoleAssistant Role = "assistant"
	// RoleTool 表示工具结果。
	RoleTool Role = "tool"
)

// Valid 报告角色是否属于当前支持的标准角色集合。
func (r Role) Valid() bool {
	switch r {
	case RoleSystem, RoleUser, RoleAssistant, RoleTool:
		return true
	default:
		return false
	}
}

// MessageSourceKind 标识消息的生产者；只有具体消费方确实需要区分时才应新增
// 来源类型。
type MessageSourceKind string

const (
	// MessageSourceUser 表示消息来自直接用户输入。
	MessageSourceUser MessageSourceKind = "user"
	// MessageSourceAgent 表示消息由 Agent 生成。
	MessageSourceAgent MessageSourceKind = "agent"
	// MessageSourceSubagent 表示消息由子 Agent 生成。
	MessageSourceSubagent MessageSourceKind = "subagent"
	// MessageSourceCompaction 表示消息是上下文压缩摘要。
	MessageSourceCompaction MessageSourceKind = "compaction"
	// MessageSourceSkill 表示消息是按 / 点名加载的技能正文。
	MessageSourceSkill MessageSourceKind = "skill"
	// MessageSourceGoal 表示消息是目标自动续行的轮次提示。
	MessageSourceGoal MessageSourceKind = "goal"
)

// MessageSource 记录只存在于宿主机侧的来源信息，不会进入提供商请求的线格式。
// LLM 适配器只序列化角色和内容。
//
// 该字段用于权限判断：Agent 生成的提示或子 Agent 的结果不能被当作直接的人类
// 消息。
type MessageSource struct {
	// Kind 是消息来源类别。
	Kind MessageSourceKind `json:"kind,omitempty"`
	// ParentTurnID 是产生该消息的父轮次标识。
	ParentTurnID string `json:"parent_turn_id,omitempty"`
	// ChildTurnID 是对应子 Agent 轮次的标识。
	ChildTurnID string `json:"child_turn_id,omitempty"`
	// CompactionID 是产生压缩摘要的检查点标识。
	CompactionID string `json:"compaction_id,omitempty"`
	// SkillName 是技能注入消息对应的技能名称。
	SkillName string `json:"skill_name,omitempty"`
}

// Message 是会话中的一条持久化消息。
type Message struct {
	// ID 是消息在持久化存储中的唯一标识。
	ID string
	// SessionID 是消息所属会话的标识。
	SessionID string
	// TurnID 是消息所属轮次的标识。
	TurnID string
	// TurnSequence 是消息所属轮次的单调递增序号。
	TurnSequence uint64
	// StepSeq 是产生或消费该消息的模型步骤序号，从 1 开始。
	StepSeq int
	// Sequence 是消息在会话内按可见顺序分配的序号。
	Sequence int64
	// Role 是消息在模型协议中的角色。
	Role Role
	// Parts 是消息内容的有序分段。
	Parts []ContentPart
	// Source 记录不发送给模型提供商的来源信息。
	Source MessageSource
	// CreatedAt 是消息创建时间。
	CreatedAt time.Time
}
