package domain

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
