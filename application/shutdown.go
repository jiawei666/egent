package application

import (
	"context"
	"log/slog"
	"time"
)

// shutdownDrainTimeout 是退出时等待 Agent 协程停下的最长时间。
//
// 取消只负责让轮次停手，工具子进程、模型流式响应收尾还需要一点时间；
// 超时后继续退出。
const shutdownDrainTimeout = 5 * time.Second

// Shutdown 取消运行中的轮次，并在仓储关闭前等待 Agent 写完收尾消息。
// 可以重复调用，ctx 只约束等待时长。
func (m *Manager) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.state.BeginShutdown()
	handles := m.state.RunningTurnHandles()
	for _, handle := range handles {
		if err := handle.Cancel(); err != nil {
			slog.Warn(
				"cancel turn on shutdown failed",
				"session_id", handle.Info().SessionID,
				"turn_id", handle.Info().TurnID,
				"error", err,
			)
		}
	}
	drainContext, cancelDrain := context.WithTimeout(ctx, shutdownDrainTimeout)
	for _, handle := range handles {
		handle.WaitDrained(drainContext, shutdownDrainTimeout)
	}
	cancelDrain()
	return nil
}
