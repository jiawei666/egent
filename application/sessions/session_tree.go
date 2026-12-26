package sessions

import (
	"context"
	"fmt"
	"strings"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// SessionTree 返回当前会话所在根会话及其全部尚未关闭的子代理会话。
//
// 当前架构只有 main/sub 两层：当前是子会话时向上取一层主会话。从子代理
// 会话调用时依然返回主会话和兄弟子代理，界面因此可以随时切回主会话或
// 其他子代理会话。根会话即使已经关闭也会保留。
func (m *Sessions) SessionTree(
	ctx context.Context,
	sessionID string,
) ([]agentturn.SessionEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}
	if !m.sessionDomain.Persistent() {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}

	current, err := m.sessionDomain.Load(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}
	var parent *agentsession.Session
	if current.ParentSessionID != "" {
		loaded, parentErr := m.sessionDomain.Load(ctx, current.ParentSessionID)
		if parentErr == nil {
			parent = loaded
		}
		// 父会话缺失时把当前会话当作根，避免整个列表不可用。
	}
	root := agentsession.TreeRoot(*current, parent)

	children, err := m.sessionDomain.ListChildren(ctx, root.ID)
	if err != nil {
		return nil, fmt.Errorf("runtime: list child sessions: %w", err)
	}
	entries := make([]agentturn.SessionEntry, 0, len(children)+1)
	entries = append(entries, m.sessionEntry(root))
	for _, child := range children {
		entries = append(entries, m.sessionEntry(child))
	}
	return entries, nil
}

// sessionEntry 组合会话元数据与本进程内的轮次状态。
func (m *Sessions) sessionEntry(session agentsession.Session) agentturn.SessionEntry {
	entry := agentturn.SessionEntry{
		Session: session,
		Status:  m.state.SessionTurnStatus(session.ID),
	}
	if handle := m.state.LatestRunningTurn(session.ID); handle != nil {
		entry.TurnID = handle.Info().TurnID
		entry.StartedAt = handle.StartedAt()
	}
	return entry
}
