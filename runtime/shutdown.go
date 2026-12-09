package runtime

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

const (
	// shutdownDrainTimeout 是退出时等待 Agent 协程停下的最长时间。
	//
	// 取消只负责让轮次停手，工具子进程、模型流式响应收尾还需要一点时间；
	// 等不到就继续退出，占用仍然会被释放，不至于把整个进程卡住。
	shutdownDrainTimeout = 5 * time.Second
)

// Shutdown 结束本进程的运行：取消运行中的轮次、等它们停下，再释放会话占用。
//
// 界面退出时必须走这一步，而不是直接让进程结束：
//   - 运行中的轮次在取消后仍会写收尾消息，等 Agent 协程停下再关仓储，
//     才不会把这些写入丢在半途；
//   - 会话占用由本进程同步删除，进程退出后其他进程立刻可以接管，
//     不用等心跳过期。
//
// 它只处理本进程的内存状态，可以重复调用；ctx 只约束等待时长。
func (m *Manager) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	m.beginShutdown()
	handles := m.runningTurnHandles()
	for _, handle := range handles {
		if err := handle.cancel(); err != nil {
			slog.Warn(
				"cancel turn on shutdown failed",
				"session_id", handle.info.SessionID,
				"turn_id", handle.info.TurnID,
				"error", err,
			)
		}
	}
	drainContext, cancelDrain := context.WithTimeout(ctx, shutdownDrainTimeout)
	for _, handle := range handles {
		handle.waitDrained(drainContext)
	}
	cancelDrain()

	sessionIDs := m.leasedSessions()
	var shutdownErr error
	for _, sessionID := range sessionIDs {
		if err := m.releaseSessionLease(ctx, sessionID); err != nil {
			shutdownErr = errors.Join(shutdownErr, err)
		}
	}
	if shutdownErr != nil {
		slog.Warn("session lease release on shutdown failed", "error", shutdownErr)
	}
	return shutdownErr
}

// runningTurnHandles 返回本进程仍在运行的轮次句柄。
func (m *Manager) runningTurnHandles() []*TurnHandle {
	m.mu.RLock()
	handles := make([]*TurnHandle, 0, len(m.turnHandles))
	for _, handle := range m.turnHandles {
		handles = append(handles, handle)
	}
	m.mu.RUnlock()

	running := make([]*TurnHandle, 0, len(handles))
	for _, handle := range handles {
		// 句柄状态在 Runtime 锁之外读取，避免和入队回调形成反向加锁。
		if !isTerminalTurnStatus(handle.Status()) {
			running = append(running, handle)
		}
	}
	return running
}

// leasedSessions 返回本进程可能还持有占用的会话。
//
// 占用是进程级的：展示过、跑过轮次、启动失败但已取得占用的会话都会留下
// 一行，所以退出时按心跳协程和轮次句柄各取一次并集。
func (m *Manager) leasedSessions() []string {
	m.mu.RLock()
	seen := make(map[string]struct{}, len(m.leaseKeepers))
	for sessionID := range m.leaseKeepers {
		seen[sessionID] = struct{}{}
	}
	for _, handle := range m.turnHandles {
		seen[handle.info.SessionID] = struct{}{}
	}
	m.mu.RUnlock()

	sessionIDs := make([]string, 0, len(seen))
	for sessionID := range seen {
		sessionIDs = append(sessionIDs, sessionID)
	}
	return sessionIDs
}

// waitDrained 等待 Agent 协程消费完事件流；超时只记录告警。
//
// 句柄结算会先于事件流结束，所以这里先等 done 再等 drained，把「轮次已收盘」
// 和「协程已停手」两个时间点分开。
func (h *TurnHandle) waitDrained(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-h.done:
	case <-ctx.Done():
		return
	}
	select {
	case <-h.drained:
	case <-ctx.Done():
		slog.Warn(
			"turn did not stop before shutdown timeout",
			"session_id", h.info.SessionID,
			"turn_id", h.info.TurnID,
			"timeout", shutdownDrainTimeout,
		)
	}
}
