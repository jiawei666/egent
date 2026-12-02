package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// SessionEntry 描述子代理列表中的一个会话及其最近轮次状态。
type SessionEntry struct {
	// Session 是会话元数据。
	Session domain.Session
	// Status 是会话最近一个轮次的状态；没有轮次时为空。
	Status TurnStatus
}

// SessionTree 返回当前会话所在根会话及其全部尚未关闭的子代理会话。
//
// 当前架构只有 main/sub 两层：当前是子会话时向上取一层主会话。从子代理
// 会话调用时依然返回主会话和兄弟子代理，界面因此可以随时切回主会话或
// 其他子代理会话。根会话即使已经关闭也会保留。
func (m *Manager) SessionTree(
	ctx context.Context,
	sessionID string,
) ([]SessionEntry, error) {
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
	if m.sessionRepo == nil {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}

	current, err := m.sessionRepo.Get(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}
	root := *current
	if root.ParentSessionID != "" {
		parent, parentErr := m.sessionRepo.Get(ctx, root.ParentSessionID)
		if parentErr == nil {
			root = *parent
		}
		// 父会话缺失时把当前会话当作根，避免整个列表不可用。
	}

	children, err := m.sessionRepo.ListChildren(ctx, root.ID)
	if err != nil {
		return nil, fmt.Errorf("runtime: list child sessions: %w", err)
	}
	entries := make([]SessionEntry, 0, len(children)+1)
	entries = append(entries, SessionEntry{
		Session: root,
		Status:  m.sessionTurnStatus(root.ID),
	})
	for _, child := range children {
		entries = append(entries, SessionEntry{
			Session: child,
			Status:  m.sessionTurnStatus(child.ID),
		})
	}
	return entries, nil
}

// sessionTurnStatus 返回会话最近一个轮次的状态。
//
// 只要还有运行中的轮次就返回 running，避免列表把仍在执行的子代理
// 显示成空闲。
func (m *Manager) sessionTurnStatus(sessionID string) TurnStatus {
	m.mu.RLock()
	handles := make([]*TurnHandle, 0, len(m.turnHandles))
	for _, handle := range m.turnHandles {
		if handle.info.SessionID == sessionID {
			handles = append(handles, handle)
		}
	}
	m.mu.RUnlock()

	// 先释放 Runtime 锁再读取轮次状态：入队回调会在持有轮次锁时
	// 获取 Runtime 锁，反过来等会形成死锁。
	var latest *TurnHandle
	running := false
	for _, handle := range handles {
		status := handle.Status()
		if status == TurnRunning || status == TurnQueued {
			running = true
		}
		if latest == nil || handle.startedAt.After(latest.startedAt) {
			latest = handle
		}
	}
	if running {
		return TurnRunning
	}
	if latest != nil {
		return latest.Status()
	}
	return ""
}

// latestRunningTurn 返回指定会话最近启动且仍在运行的轮次。
func (m *Manager) latestRunningTurn(sessionID string) *TurnHandle {
	m.mu.RLock()
	handles := make([]*TurnHandle, 0, len(m.turnHandles))
	for _, handle := range m.turnHandles {
		if handle.info.SessionID == sessionID {
			handles = append(handles, handle)
		}
	}
	m.mu.RUnlock()

	var latest *TurnHandle
	for _, handle := range handles {
		if handle.Status() != TurnRunning {
			continue
		}
		if latest == nil || handle.startedAt.After(latest.startedAt) {
			latest = handle
		}
	}
	return latest
}
