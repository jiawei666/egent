package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"gorm.io/gorm"
)

// sessionLeaseRecord 是 session_leases 表的行映射。
type sessionLeaseRecord struct {
	// SessionID 是被占用的会话标识，同时作为主键。
	SessionID string `gorm:"column:session_id;primaryKey;type:text"`
	// Owner 是占用者实例标识。
	Owner string `gorm:"column:owner;not null"`
	// PID 是占用者进程号。
	PID int `gorm:"column:pid;not null;default:0"`
	// AcquiredAt 是取得占用的时间。
	AcquiredAt time.Time `gorm:"column:acquired_at;not null"`
	// HeartbeatAt 是最近一次心跳时间。
	HeartbeatAt time.Time `gorm:"column:heartbeat_at;not null"`
}

// TableName 返回会话占用记录对应的数据库表名。
func (sessionLeaseRecord) TableName() string {
	return "session_leases"
}

// SessionLeaseStore 负责会话占用表的读写。
type SessionLeaseStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewSessionLeaseStore 创建会话占用仓储。
func NewSessionLeaseStore(db *gorm.DB, location *time.Location) *SessionLeaseStore {
	return &SessionLeaseStore{
		db:       db,
		location: location,
	}
}

// Acquire 取得会话占用；其他持有者的心跳未过期时返回占用冲突。
func (s *SessionLeaseStore) Acquire(
	ctx context.Context,
	lease domain.SessionLease,
	staleBefore time.Time,
) error {
	if lease.SessionID == "" {
		return fmt.Errorf("acquire session lease: session id is required")
	}
	if lease.Owner == "" {
		return fmt.Errorf("acquire session lease: owner is required")
	}
	return withBusyRetry(ctx, func() error {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// 用 Find 而不是 First：没有占用是最常见的情况，GORM 会把
			// First 的 ErrRecordNotFound 写进日志，糊住终端界面。
			var rows []sessionLeaseRecord
			if err := tx.Where("session_id = ?", lease.SessionID).
				Limit(1).
				Find(&rows).Error; err != nil {
				return fmt.Errorf("read session lease: %w", err)
			}
			if len(rows) == 0 {
				created := sessionLeaseRecord{
					SessionID:   lease.SessionID,
					Owner:       lease.Owner,
					PID:         lease.PID,
					AcquiredAt:  inLocation(lease.AcquiredAt, s.location),
					HeartbeatAt: inLocation(lease.HeartbeatAt, s.location),
				}
				if err := tx.Create(&created).Error; err != nil {
					return fmt.Errorf("create session lease: %w", err)
				}
				return nil
			}
			row := rows[0]

			if row.Owner != lease.Owner && !row.HeartbeatAt.Before(staleBefore) {
				return fmt.Errorf(
					"%w: %s",
					apperrors.ErrStorageLeaseBusy,
					lease.SessionID,
				)
			}
			// 同一 owner 继续沿用原取得时间，只替换轮次和心跳。
			acquiredAt := row.AcquiredAt
			if row.Owner != lease.Owner {
				acquiredAt = inLocation(lease.AcquiredAt, s.location)
			}
			updated := tx.Model(&sessionLeaseRecord{}).
				Where("session_id = ?", lease.SessionID).
				Updates(map[string]any{
					"owner":        lease.Owner,
					"pid":          lease.PID,
					"acquired_at":  acquiredAt,
					"heartbeat_at": inLocation(lease.HeartbeatAt, s.location),
				})
			if updated.Error != nil {
				return fmt.Errorf("take over session lease: %w", updated.Error)
			}
			return nil
		})
	})
}

// Heartbeat 刷新指定持有者的占用心跳。
func (s *SessionLeaseStore) Heartbeat(
	ctx context.Context,
	sessionID string,
	owner string,
	at time.Time,
) error {
	if sessionID == "" {
		return fmt.Errorf("heartbeat session lease: session id is required")
	}
	result := s.db.WithContext(ctx).
		Model(&sessionLeaseRecord{}).
		Where("session_id = ? AND owner = ?", sessionID, owner).
		Update("heartbeat_at", inLocation(at, s.location))
	if result.Error != nil {
		return fmt.Errorf("heartbeat session lease: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w: %s", apperrors.ErrStorageNotFound, sessionID)
	}
	return nil
}

// Release 释放指定持有者的占用；占用不存在或已易主时保持原状。
func (s *SessionLeaseStore) Release(
	ctx context.Context,
	sessionID string,
	owner string,
) error {
	if sessionID == "" {
		return fmt.Errorf("release session lease: session id is required")
	}
	result := s.db.WithContext(ctx).
		Where("session_id = ? AND owner = ?", sessionID, owner).
		Delete(&sessionLeaseRecord{})
	if result.Error != nil {
		return fmt.Errorf("release session lease: %w", result.Error)
	}
	return nil
}

// Get 读取会话占用；没有记录时返回统一的未找到错误。
func (s *SessionLeaseStore) Get(
	ctx context.Context,
	sessionID string,
) (*domain.SessionLease, error) {
	if sessionID == "" {
		return nil, fmt.Errorf("get session lease: session id is required")
	}
	// 同样用 Find：没有占用是常态，不能作为错误写进日志。
	var rows []sessionLeaseRecord
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Limit(1).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("get session lease: %w", err)
	}
	if len(rows) == 0 {
		return nil, apperrors.ErrStorageNotFound
	}
	row := rows[0]
	return &domain.SessionLease{
		SessionID:   row.SessionID,
		Owner:       row.Owner,
		PID:         row.PID,
		AcquiredAt:  inLocation(row.AcquiredAt, s.location),
		HeartbeatAt: inLocation(row.HeartbeatAt, s.location),
	}, nil
}
