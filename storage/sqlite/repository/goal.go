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

// GoalStore 负责 goals 表的读取与变更。
type GoalStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewGoalStore 创建 goal 仓储。
func NewGoalStore(db *gorm.DB, location *time.Location) *GoalStore {
	return &GoalStore{
		db:       db,
		location: location,
	}
}

// goalRecord 是 goals 表的行映射。
type goalRecord struct {
	// SessionID 是会话主键，一个会话最多一个 goal。
	SessionID string `gorm:"column:session_id;primaryKey;type:text"`
	// Objective 是完成标准。
	Objective string `gorm:"column:objective;not null"`
	// Status 是生命周期状态。
	Status string `gorm:"column:status;not null"`
	// TurnsStarted 是已经开始的续行轮数。
	TurnsStarted int `gorm:"column:turns_started;not null;default:0"`
	// MaxTurns 是允许的最大续行轮数。
	MaxTurns int `gorm:"column:max_turns;not null"`
	// BlockedReason 是阻塞原因。
	BlockedReason string `gorm:"column:blocked_reason;not null;default:''"`
	// Revision 是乐观并发版本。
	Revision int64 `gorm:"column:revision;not null;default:1"`
	// CreatedAt 是创建时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
	// UpdatedAt 是最后变更时间。
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName 固定 goals 表名。
func (goalRecord) TableName() string {
	return "goals"
}

// Get 读取会话的 goal；没有时返回 nil 且不报错。
func (s *GoalStore) Get(ctx context.Context, sessionID string) (*domain.Goal, error) {
	var row goalRecord
	err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get goal: %w", err)
	}
	goal, err := s.domainGoal(row)
	if err != nil {
		return nil, err
	}
	return &goal, nil
}

// Create 创建新 goal；会话已有 goal 时返回冲突错误。
func (s *GoalStore) Create(ctx context.Context, goal domain.Goal) error {
	row := goalRecord{
		SessionID:     goal.SessionID,
		Objective:     goal.Objective,
		Status:        string(goal.Status),
		TurnsStarted:  goal.TurnsStarted,
		MaxTurns:      goal.MaxTurns,
		BlockedReason: goal.BlockedReason,
		Revision:      1,
		CreatedAt:     inLocation(goal.CreatedAt, s.location),
		UpdatedAt:     inLocation(goal.UpdatedAt, s.location),
	}
	err := s.db.WithContext(ctx).Create(&row).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return fmt.Errorf("%w: %s", apperrors.ErrStorageGoalExists, goal.SessionID)
	}
	if err != nil {
		return fmt.Errorf("create goal: %w", err)
	}
	return nil
}

// Update 以 Revision 为条件替换记录，返回递增版本后的新记录。
func (s *GoalStore) Update(
	ctx context.Context,
	goal domain.Goal,
) (domain.Goal, error) {
	updatedAt := time.Now()
	result := s.db.WithContext(ctx).
		Model(&goalRecord{}).
		Where("session_id = ? AND revision = ?", goal.SessionID, goal.Revision).
		Updates(map[string]any{
			"objective":      goal.Objective,
			"status":         string(goal.Status),
			"turns_started":  goal.TurnsStarted,
			"max_turns":      goal.MaxTurns,
			"blocked_reason": goal.BlockedReason,
			"revision":       goal.Revision + 1,
			"updated_at":     inLocation(updatedAt, s.location),
		})
	if result.Error != nil {
		return domain.Goal{}, fmt.Errorf("update goal: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return domain.Goal{}, fmt.Errorf(
			"%w: %s revision %d",
			apperrors.ErrStorageGoalStale,
			goal.SessionID,
			goal.Revision,
		)
	}
	goal.Revision++
	goal.UpdatedAt = inLocation(updatedAt, s.location)
	return goal, nil
}

// Delete 删除会话的 goal；记录不存在时保持原状。
func (s *GoalStore) Delete(ctx context.Context, sessionID string) error {
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Delete(&goalRecord{}).Error; err != nil {
		return fmt.Errorf("delete goal: %w", err)
	}
	return nil
}

// BeginTurn 原子地为 active 且未达上限的 goal 预留下一轮。
//
// 条件更新让并发续行只有一个能成功；失败时回读记录区分未找到、状态不符
// 和轮次耗尽三种原因。
func (s *GoalStore) BeginTurn(
	ctx context.Context,
	sessionID string,
	at time.Time,
) (domain.Goal, error) {
	result := s.db.WithContext(ctx).
		Model(&goalRecord{}).
		Where(
			"session_id = ? AND status = ? AND turns_started < max_turns",
			sessionID,
			string(domain.GoalActive),
		).
		Updates(map[string]any{
			"turns_started": gorm.Expr("turns_started + 1"),
			"revision":      gorm.Expr("revision + 1"),
			"updated_at":    inLocation(at, s.location),
		})
	if result.Error != nil {
		return domain.Goal{}, fmt.Errorf("begin goal turn: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		goal, err := s.Get(ctx, sessionID)
		if err != nil {
			return domain.Goal{}, err
		}
		switch {
		case goal == nil:
			return domain.Goal{}, fmt.Errorf(
				"%w: goal %s",
				apperrors.ErrStorageNotFound,
				sessionID,
			)
		case goal.Status != domain.GoalActive:
			return domain.Goal{}, fmt.Errorf(
				"%w: goal %s is %s",
				apperrors.ErrStorageGoalStale,
				sessionID,
				goal.Status,
			)
		default:
			return domain.Goal{}, fmt.Errorf(
				"%w: goal %s used %d of %d turns",
				apperrors.ErrStorageGoalTurnLimit,
				sessionID,
				goal.TurnsStarted,
				goal.MaxTurns,
			)
		}
	}
	goal, err := s.Get(ctx, sessionID)
	if err != nil {
		return domain.Goal{}, err
	}
	if goal == nil {
		return domain.Goal{}, fmt.Errorf(
			"%w: goal %s",
			apperrors.ErrStorageNotFound,
			sessionID,
		)
	}
	return *goal, nil
}

// domainGoal 把数据库行转换为领域对象。
func (s *GoalStore) domainGoal(row goalRecord) (domain.Goal, error) {
	return domain.Goal{
		SessionID:     row.SessionID,
		Objective:     row.Objective,
		Status:        domain.GoalStatus(row.Status),
		TurnsStarted:  row.TurnsStarted,
		MaxTurns:      row.MaxTurns,
		BlockedReason: row.BlockedReason,
		Revision:      row.Revision,
		CreatedAt:     inLocation(row.CreatedAt, s.location),
		UpdatedAt:     inLocation(row.UpdatedAt, s.location),
	}, nil
}
