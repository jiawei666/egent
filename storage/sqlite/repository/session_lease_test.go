package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/jiawei666/egent/storage/sqlite/migration"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newLeaseTestStore 创建使用内存数据库的会话占用仓储。
func newLeaseTestStore(t *testing.T) *SessionLeaseStore {
	t.Helper()
	return NewSessionLeaseStore(openPersistenceTestDB(t), time.UTC)
}

// TestSessionLeaseRejectsConcurrentOwner 验证未过期的占用会拒绝其他进程。
func TestSessionLeaseRejectsConcurrentOwner(t *testing.T) {
	store := newLeaseTestStore(t)
	ctx := context.Background()
	now := time.Now()

	if err := store.Acquire(ctx, domain.SessionLease{
		SessionID:   "session-a",
		Owner:       "owner-1",
		PID:         1001,
		AcquiredAt:  now,
		HeartbeatAt: now,
	}, now.Add(-leaseTestStaleAfter)); err != nil {
		t.Fatalf("Acquire(owner-1) error = %v", err)
	}
	err := store.Acquire(ctx, domain.SessionLease{
		SessionID:   "session-a",
		Owner:       "owner-2",
		PID:         1002,
		AcquiredAt:  now,
		HeartbeatAt: now,
	}, now.Add(-leaseTestStaleAfter))
	if !errors.Is(err, apperrors.ErrStorageLeaseBusy) {
		t.Fatalf("Acquire(owner-2) error = %v, want ErrStorageLeaseBusy", err)
	}

	lease, err := store.Get(ctx, "session-a")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if lease.Owner != "owner-1" || lease.PID != 1001 {
		t.Fatalf("lease = %#v, want owner-1 holding the session", lease)
	}
}

// TestSessionLeaseTakeoverAfterStale 验证心跳过期后其他进程可以接管占用。
func TestSessionLeaseTakeoverAfterStale(t *testing.T) {
	store := newLeaseTestStore(t)
	ctx := context.Background()
	now := time.Now()
	stale := now.Add(-2 * leaseTestStaleAfter)

	if err := store.Acquire(ctx, domain.SessionLease{
		SessionID:   "session-a",
		Owner:       "owner-1",
		PID:         1001,
		AcquiredAt:  stale,
		HeartbeatAt: stale,
	}, stale.Add(-leaseTestStaleAfter)); err != nil {
		t.Fatalf("Acquire(owner-1) error = %v", err)
	}
	if err := store.Acquire(ctx, domain.SessionLease{
		SessionID:   "session-a",
		Owner:       "owner-2",
		PID:         1002,
		AcquiredAt:  now,
		HeartbeatAt: now,
	}, now.Add(-leaseTestStaleAfter)); err != nil {
		t.Fatalf("Acquire(owner-2) error = %v", err)
	}
	lease, err := store.Get(ctx, "session-a")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if lease.Owner != "owner-2" || lease.PID != 1002 {
		t.Fatalf("lease = %#v, want owner-2 to take over", lease)
	}
}

// TestSessionLeaseHeartbeatAndReleaseGuardOwner 验证心跳和释放只作用于本持有者。
func TestSessionLeaseHeartbeatAndReleaseGuardTurn(t *testing.T) {
	store := newLeaseTestStore(t)
	ctx := context.Background()
	now := time.Now()

	if err := store.Acquire(ctx, domain.SessionLease{
		SessionID:   "session-a",
		Owner:       "owner-1",
		PID:         1001,
		AcquiredAt:  now,
		HeartbeatAt: now,
	}, now.Add(-leaseTestStaleAfter)); err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}

	later := now.Add(time.Second)
	if err := store.Heartbeat(ctx, "session-a", "owner-2", later); !errors.Is(
		err,
		apperrors.ErrStorageNotFound,
	) {
		t.Fatalf("Heartbeat(other owner) error = %v, want ErrStorageNotFound", err)
	}
	if err := store.Heartbeat(ctx, "session-a", "owner-1", later); err != nil {
		t.Fatalf("Heartbeat() error = %v", err)
	}
	lease, err := store.Get(ctx, "session-a")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !lease.HeartbeatAt.Equal(later) {
		t.Fatalf("heartbeat = %v, want %v", lease.HeartbeatAt, later)
	}

	if err := store.Release(ctx, "session-a", "owner-2"); err != nil {
		t.Fatalf("Release(other owner) error = %v", err)
	}
	if _, err := store.Get(ctx, "session-a"); err != nil {
		t.Fatalf("Get() after foreign release error = %v, want lease kept", err)
	}
	if err := store.Release(ctx, "session-a", "owner-1"); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if _, err := store.Get(ctx, "session-a"); !errors.Is(
		err,
		apperrors.ErrStorageNotFound,
	) {
		t.Fatalf("Get() after release error = %v, want ErrStorageNotFound", err)
	}
}

// leaseTestStaleAfter 是仓储测试里判定心跳过期的窗口。
const leaseTestStaleAfter = 20 * time.Second

// TestSessionLeaseMissingIsNotLogged 验证没有占用时不会把 record not found 写进日志。
//
// 会话占用查询在每次切换会话和轮询时都会跑，未命中是常态；一旦 GORM 把它
// 当成错误打印，日志会直接糊住正在运行的终端界面。
func TestSessionLeaseMissingIsNotLogged(t *testing.T) {
	var output bytes.Buffer
	store := NewSessionLeaseStore(
		openLeaseLogTestDB(t, &output),
		time.UTC,
	)
	ctx := context.Background()
	now := time.Now()

	if _, err := store.Get(ctx, "session-missing"); !errors.Is(
		err,
		apperrors.ErrStorageNotFound,
	) {
		t.Fatalf("Get() error = %v, want ErrStorageNotFound", err)
	}
	if err := store.Acquire(ctx, domain.SessionLease{
		SessionID:   "session-missing",
		Owner:       "owner-1",
		PID:         1001,
		AcquiredAt:  now,
		HeartbeatAt: now,
	}, now.Add(-leaseTestStaleAfter)); err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	if logs := output.String(); strings.Contains(logs, "record not found") {
		t.Fatalf("session lease lookups logged record-not-found:\n%s", logs)
	}
}

// openLeaseLogTestDB 打开把 SQL 日志写入指定缓冲区的内存数据库。
func openLeaseLogTestDB(t *testing.T, output io.Writer) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlitegorm.Open(":memory:"), &gorm.Config{
		Logger: logger.New(
			log.New(output, "", 0),
			logger.Config{
				SlowThreshold:             time.Second,
				LogLevel:                  logger.Info,
				IgnoreRecordNotFoundError: false,
				Colorful:                  false,
			},
		),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := migration.Up(context.Background(), sqlDB); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	return db
}
