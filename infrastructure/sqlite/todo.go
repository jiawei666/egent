package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// TodoStore 负责 session_todos 表的读写。
//
// 一个会话一行：清单是整表替换的可变状态，不保留历史版本。
type TodoStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewTodoStore 创建清单仓储。
func NewTodoStore(db *gorm.DB, location *time.Location) *TodoStore {
	return &TodoStore{
		db:       db,
		location: location,
	}
}

// todoRecord 是 session_todos 表的行映射。
type todoRecord struct {
	// SessionID 是会话主键，一个会话最多一份清单。
	SessionID string `gorm:"column:session_id;primaryKey;type:text"`
	// TodosJSON 是清单条目的 JSON 表示。
	TodosJSON string `gorm:"column:todos;not null;default:'[]'"`
	// UpdatedAt 是最后一次整表替换的时间。
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName 固定 session_todos 表名。
func (todoRecord) TableName() string {
	return "session_todos"
}

// Get 读取会话清单；没有记录时返回空清单且不报错。
func (s *TodoStore) Get(
	ctx context.Context,
	sessionID string,
) (*agentturn.TurnPlan, error) {
	var row todoRecord
	result := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Limit(1).
		Find(&row)
	if result.Error != nil {
		return nil, fmt.Errorf("get session todos: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return &agentturn.TurnPlan{SessionID: sessionID}, nil
	}
	items := make([]agentturn.TodoItem, 0)
	if row.TodosJSON != "" {
		if err := json.Unmarshal([]byte(row.TodosJSON), &items); err != nil {
			return nil, fmt.Errorf("decode session todos: %w", err)
		}
	}
	return &agentturn.TurnPlan{
		SessionID: sessionID,
		Items:     items,
		UpdatedAt: inLocation(row.UpdatedAt, s.location),
	}, nil
}

// Save 用给定条目整表替换会话清单。
func (s *TodoStore) Save(ctx context.Context, todos agentturn.TurnPlan) error {
	encoded, err := json.Marshal(todos.Items)
	if err != nil {
		return fmt.Errorf("encode session todos: %w", err)
	}
	updatedAt := todos.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now()
	}
	row := todoRecord{
		SessionID: todos.SessionID,
		TodosJSON: string(encoded),
		UpdatedAt: inLocation(updatedAt, s.location),
	}
	if err := s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "session_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"todos", "updated_at"}),
		}).
		Create(&row).Error; err != nil {
		return fmt.Errorf("save session todos: %w", err)
	}
	return nil
}

// Clear 清空会话清单；没有记录时保持原状。
func (s *TodoStore) Clear(ctx context.Context, sessionID string) error {
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Delete(&todoRecord{}).Error; err != nil {
		return fmt.Errorf("clear session todos: %w", err)
	}
	return nil
}
