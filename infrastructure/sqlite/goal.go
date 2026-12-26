package sqlite

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	apperrors "github.com/jiawei666/egent/pkg/errors"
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
func (s *GoalStore) Get(ctx context.Context, sessionID string) (*agentsession.Goal, error) {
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
	goal, err := domainGoal(row, s.location)
	if err != nil {
		return nil, err
	}
	return &goal, nil
}

// Create 创建新 goal；会话已有 goal 时返回冲突错误。
func (s *GoalStore) Create(ctx context.Context, goal agentsession.Goal) error {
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
	goal agentsession.Goal,
) (agentsession.Goal, error) {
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
		return agentsession.Goal{}, fmt.Errorf("update goal: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return agentsession.Goal{}, fmt.Errorf(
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

// DeleteIfRevision 只在记录版本仍是 revision 时删除会话的 goal。
//
// 会话与版本在同一条 SQL 里比较：版本被接受事务或其他变更推进过，这条删除
// 就不会命中，调用方据此知道不能把目标当成自己的写入删掉。
func (s *GoalStore) DeleteIfRevision(
	ctx context.Context,
	sessionID string,
	revision int64,
) (bool, error) {
	result := s.db.WithContext(ctx).
		Where("session_id = ? AND revision = ?", sessionID, revision).
		Delete(&goalRecord{})
	if result.Error != nil {
		return false, fmt.Errorf("delete goal revision %d: %w", revision, result.Error)
	}
	return result.RowsAffected > 0, nil
}

// domainGoal 把数据库行转换为领域对象；接受事务与目标仓储共用。
func domainGoal(row goalRecord, location *time.Location) (agentsession.Goal, error) {
	return agentsession.Goal{
		SessionID:     row.SessionID,
		Objective:     row.Objective,
		Status:        agentsession.GoalStatus(row.Status),
		TurnsStarted:  row.TurnsStarted,
		MaxTurns:      row.MaxTurns,
		BlockedReason: row.BlockedReason,
		Revision:      row.Revision,
		CreatedAt:     inLocation(row.CreatedAt, location),
		UpdatedAt:     inLocation(row.UpdatedAt, location),
	}, nil
}
