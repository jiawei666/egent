package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"gorm.io/gorm"
)

// SessionStore 负责会话表的创建、读取和轮次序号分配。
type SessionStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewSessionStore 创建会话仓储。
func NewSessionStore(db *gorm.DB, location *time.Location) *SessionStore {
	return &SessionStore{
		db:       db,
		location: location,
	}
}

// sessionRecord 是 sessions 表的行映射。
type sessionRecord struct {
	// ID 是会话主键。
	ID string `gorm:"column:id;primaryKey;type:text"`
	// Title 是会话标题。
	Title string `gorm:"column:title;not null;default:''"`
	// ParentSessionID 是子 Agent 会话的父会话标识。
	ParentSessionID string `gorm:"column:parent_session_id;not null;default:''"`
	// InitialInstruction 是会话的基础系统指令。
	InitialInstruction string `gorm:"column:initial_instruction;not null;default:''"`
	// TurnCount 是已经分配的轮次数。
	TurnCount uint64 `gorm:"column:turn_count;not null;default:0"`
	// CreatedAt 是会话创建时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
	// UpdatedAt 是会话最后更新时间。
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName 返回会话记录对应的数据库表名。
func (sessionRecord) TableName() string {
	return "sessions"
}

// Create 插入一条新会话记录。
func (s *SessionStore) Create(ctx context.Context, session *domain.Session) error {
	if session == nil {
		return fmt.Errorf("session is nil")
	}

	row := sessionRecord{
		ID:                 session.ID,
		Title:              session.Title,
		ParentSessionID:    session.ParentSessionID,
		InitialInstruction: session.InitialInstruction,
		TurnCount:          session.TurnCount,
		CreatedAt:          inLocation(session.CreatedAt, s.location),
		UpdatedAt:          inLocation(session.UpdatedAt, s.location),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// Get 按标识读取会话；不存在时返回统一的未找到错误。
func (s *SessionStore) Get(ctx context.Context, sessionID string) (*domain.Session, error) {
	var row sessionRecord
	if err := s.db.WithContext(ctx).
		Where("id = ?", sessionID).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrStorageNotFound
		}
		return nil, fmt.Errorf("get session: %w", err)
	}

	return &domain.Session{
		ID:                 row.ID,
		Title:              row.Title,
		ParentSessionID:    row.ParentSessionID,
		InitialInstruction: row.InitialInstruction,
		TurnCount:          row.TurnCount,
		CreatedAt:          inLocation(row.CreatedAt, s.location),
		UpdatedAt:          inLocation(row.UpdatedAt, s.location),
	}, nil
}

// List 按最近更新时间倒序返回会话。
func (s *SessionStore) List(
	ctx context.Context,
	limit int,
) ([]domain.Session, error) {
	query := s.db.WithContext(ctx).
		Order("updated_at DESC, created_at DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}

	var rows []sessionRecord
	if err := query.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	sessions := make([]domain.Session, 0, len(rows))
	for _, row := range rows {
		sessions = append(sessions, domain.Session{
			ID:                 row.ID,
			Title:              row.Title,
			ParentSessionID:    row.ParentSessionID,
			InitialInstruction: row.InitialInstruction,
			TurnCount:          row.TurnCount,
			CreatedAt:          inLocation(row.CreatedAt, s.location),
			UpdatedAt:          inLocation(row.UpdatedAt, s.location),
		})
	}
	return sessions, nil
}

// NextTurnSequence 原子地递增并返回会话的轮次序号。
func (s *SessionStore) NextTurnSequence(
	ctx context.Context,
	sessionID string,
) (uint64, error) {
	if sessionID == "" {
		return 0, fmt.Errorf("next turn sequence: id is required")
	}

	var sequence uint64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&sessionRecord{}).
			Where("id = ?", sessionID).
			Updates(map[string]any{
				"turn_count": gorm.Expr("turn_count + 1"),
				"updated_at": inLocation(time.Now(), s.location),
			})
		if result.Error != nil {
			return fmt.Errorf("increment turn sequence: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("%w: %s", apperrors.ErrStorageNotFound, sessionID)
		}

		var row sessionRecord
		if err := tx.Select("turn_count").
			Where("id = ?", sessionID).
			First(&row).Error; err != nil {
			return fmt.Errorf("read turn sequence: %w", err)
		}
		sequence = row.TurnCount
		return nil
	})
	if err != nil {
		return 0, err
	}
	return sequence, nil
}
