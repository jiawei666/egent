package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

const (
	// leaseHeartbeatInterval 是运行中轮次刷新会话占用心跳的间隔。
	leaseHeartbeatInterval = 5 * time.Second
	// leaseStaleAfter 是没有心跳多久后视为占用已经失效。
	//
	// 进程崩溃后不会执行释放，留出的窗口既能覆盖一次心跳抖动，也能让
	// 其他进程在十几秒内接管会话。
	leaseStaleAfter = 20 * time.Second
	// leaseOperationTimeout 是单次占用读写操作的上限。
	leaseOperationTimeout = 5 * time.Second
)

// SessionOccupancy 描述会话是否正被另一个进程的轮次占用。
type SessionOccupancy struct {
	// Held 表示占用存在且属于其他进程，本进程不能在这里启动轮次。
	Held bool
	// PID 是占用进程的操作系统进程号；未知时为零。
	PID int
}

// HoldSession 让本进程长期持有某个会话：打开或切换过去就算持有。
//
// 持有是进程级的：界面切走、会话不再展示都不释放，一直持有到进程退出
// （Manager.Shutdown）或心跳过期。这样可以避免「刚在别的窗口干过活，
// 切个会话就被另一个进程抢走」这类反直觉的接管。
func (m *Manager) HoldSession(ctx context.Context, sessionID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("runtime: session id is required")
	}
	if m.leaseRepo == nil {
		return nil
	}
	if err := m.acquireSessionLease(ctx, sessionID); err != nil {
		return err
	}
	m.startLeaseKeeper(sessionID)
	return nil
}

// startLeaseKeeper 为会话启动心跳协程；已经启动时保持原样。
func (m *Manager) startLeaseKeeper(sessionID string) {
	if m.leaseRepo == nil {
		return
	}
	m.mu.Lock()
	if _, exists := m.leaseKeepers[sessionID]; exists {
		m.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	m.leaseKeepers[sessionID] = stop
	m.mu.Unlock()
	go m.keepSessionLease(sessionID, m.ownerID, stop)
}

// releaseSessionLease 停止会话心跳并同步删除占用行，只用于进程退出。
//
// 删除放在同步路径上，不留给心跳协程退出时补做：进程退出时数据库随时可能
// 关闭，异步释放会失败并把占用留在表里，其他进程只能等心跳过期才能接管。
func (m *Manager) releaseSessionLease(
	ctx context.Context,
	sessionID string,
) error {
	repository := m.leaseRepo
	if repository == nil || sessionID == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	stop := m.leaseKeepers[sessionID]
	delete(m.leaseKeepers, sessionID)
	m.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if err := repository.Release(ctx, sessionID, m.ownerID); err != nil {
		return fmt.Errorf("runtime: release session lease: %w", err)
	}
	return nil
}

// acquireSessionLease 在启动轮次前取得会话占用。
//
// 被其他进程持有时返回 ErrRuntimeSessionOccupied，让调用方提示会话已被
// 占用而不是把并发写入留到消息层再暴露。
func (m *Manager) acquireSessionLease(
	ctx context.Context,
	sessionID string,
) error {
	repository := m.leaseRepo
	if repository == nil {
		return nil
	}
	now := time.Now()
	lease := domain.SessionLease{
		SessionID:   sessionID,
		Owner:       m.ownerID,
		PID:         m.pid,
		AcquiredAt:  now,
		HeartbeatAt: now,
	}
	if err := repository.Acquire(ctx, lease, now.Add(-leaseStaleAfter)); err != nil {
		if errors.Is(err, apperrors.ErrStorageLeaseBusy) {
			return fmt.Errorf(
				"%w: %s",
				apperrors.ErrRuntimeSessionOccupied,
				sessionID,
			)
		}
		return fmt.Errorf("runtime: acquire session lease: %w", err)
	}
	return nil
}

// keepSessionLease 周期刷新占用心跳，直到进程退出时被停止。
//
// 同一个会话在进程内只会有一个心跳协程，由 leaseKeepers 去重；协程退出时
// 不再碰数据库，删除占用由 releaseSessionLease 同步完成，避免和进程退出时的
// 连接关闭抢同一张表。
func (m *Manager) keepSessionLease(
	sessionID string,
	owner string,
	done <-chan struct{},
) {
	repository := m.leaseRepo
	if repository == nil {
		return
	}
	ticker := time.NewTicker(leaseHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(
				context.Background(),
				leaseOperationTimeout,
			)
			err := repository.Heartbeat(ctx, sessionID, owner, time.Now())
			cancel()
			// 会话已经被别的进程接管时，本轮心跳失效是预期分支。
			if errors.Is(err, apperrors.ErrStorageNotFound) {
				continue
			}
			if err != nil {
				slog.Warn(
					"session lease heartbeat failed",
					"session_id", sessionID,
					"error", err,
				)
			}
		}
	}
}

// SessionOccupancy 返回会话是否被其他进程的轮次占用。
//
// 心跳过期或占用属于本进程时不视为被占用：前者说明持有进程已经退出，
// 后者是本进程自己正在跑的轮次。
func (m *Manager) SessionOccupancy(
	ctx context.Context,
	sessionID string,
) (SessionOccupancy, error) {
	repository := m.leaseRepo
	if repository == nil {
		return SessionOccupancy{}, nil
	}
	lease, err := repository.Get(ctx, sessionID)
	if errors.Is(err, apperrors.ErrStorageNotFound) {
		return SessionOccupancy{}, nil
	}
	if err != nil {
		return SessionOccupancy{}, fmt.Errorf(
			"runtime: load session lease %s: %w",
			sessionID,
			err,
		)
	}
	if lease.Owner == m.ownerID {
		return SessionOccupancy{}, nil
	}
	if time.Since(lease.HeartbeatAt) > leaseStaleAfter {
		return SessionOccupancy{}, nil
	}
	return SessionOccupancy{Held: true, PID: lease.PID}, nil
}

// newLeaseOwner 生成进程实例标识，用于区分同一数据库上的不同 egent 进程。
func newLeaseOwner() string {
	return nextRuntimeID("owner")
}

// currentProcessID 返回当前进程号，供界面提示占用来源。
func currentProcessID() int {
	return os.Getpid()
}
