package collaboration

import (
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// SubagentCloseResult 描述一次关闭子 Agent 的尝试结果。
type SubagentCloseResult struct {
	// SessionID 是子 Agent 会话标识。
	SessionID string `json:"session_id"`
	// TurnID 是该会话最近一个轮次的标识；本进程没有它的轮次时为空。
	TurnID string `json:"turn_id,omitempty"`
	// Title 是子会话标题。
	Title string `json:"title,omitempty"`
	// Status 是关闭前的轮次状态；本进程没有它的轮次时为空。
	Status agentturn.TurnStatus `json:"status,omitempty"`
	// Closed 表示会话已经关闭。
	Closed bool `json:"closed"`
	// Error 是该子 Agent 没有关闭的原因；关闭成功时为空。
	Error string `json:"error,omitempty"`
}

// SubagentEntry 描述一个仍未关闭的子 Agent 会话。
type SubagentEntry struct {
	// SessionID 是子会话标识，也是 close_subagent 的可用目标。
	SessionID string `json:"session_id"`
	// TurnID 是该会话最近一个轮次的标识；本进程没有它的轮次时为空。
	TurnID string `json:"turn_id,omitempty"`
	// Title 是子会话标题。
	Title string `json:"title"`
	// Status 是该会话最近一个轮次的状态；本进程没有它的轮次时为空。
	Status agentturn.TurnStatus `json:"status,omitempty"`
}
