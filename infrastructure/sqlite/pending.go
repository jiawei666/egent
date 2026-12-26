package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// pendingInputRecord 是 pending_inputs 表的行映射。
//
// 待处理输入是“投给下一轮、下一轮还没接受”的消息：先落库，接受事务消费时
// 同事务删除。它不属于历史，重载客户端读不到它，只有下一次接受会带上去。
type pendingInputRecord struct {
	// ID 是待处理输入的标识，接受后作为消息标识沿用。
	ID string `gorm:"column:id;primaryKey;type:text"`
	// SessionID 是目标会话。
	SessionID string `gorm:"column:session_id;not null;index"`
	// Position 是会话内投递顺序。
	Position int64 `gorm:"column:position;not null"`
	// Role 是消息角色。
	Role string `gorm:"column:role;not null"`
	// Parts 是 JSON 编码的消息分段。
	Parts string `gorm:"column:parts;not null"`
	// Source 是 JSON 编码的消息来源。
	Source string `gorm:"column:source;not null;default:'{}'"`
	// CreatedAt 是投递时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName 返回待处理输入对应的数据库表名。
func (pendingInputRecord) TableName() string {
	return "pending_inputs"
}

// PendingStore 持久化投给下一轮的输入。
type PendingStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewPendingStore 创建待处理输入仓储。
func NewPendingStore(db *gorm.DB, location *time.Location) *PendingStore {
	return &PendingStore{db: db, location: location}
}

// Append 按投递顺序保存一批待处理输入，返回补齐标识与时间的副本。
func (s *PendingStore) Append(
	ctx context.Context,
	sessionID string,
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	if len(messages) == 0 {
		return nil, nil
	}
	assigned := make([]convmessage.Message, 0, len(messages))
	err := withBusyRetry(ctx, func() error {
		assigned = assigned[:0]
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var lastPosition int64
			if err := tx.Model(&pendingInputRecord{}).
				Where("session_id = ?", sessionID).
				Select("COALESCE(MAX(position), 0)").
				Scan(&lastPosition).Error; err != nil {
				return fmt.Errorf("read pending position: %w", err)
			}
			rows := make([]pendingInputRecord, 0, len(messages))
			now := inLocation(time.Now(), s.location)
			for index, message := range messages {
				parts, err := marshalParts(message.Parts)
				if err != nil {
					return err
				}
				source, err := json.Marshal(message.Source)
				if err != nil {
					return fmt.Errorf("marshal pending source: %w", err)
				}
				record := message
				if record.ID == "" {
					record.ID = newRecordID("pending")
				}
				record.SessionID = sessionID
				if record.CreatedAt.IsZero() {
					record.CreatedAt = now
				}
				assigned = append(assigned, record)
				rows = append(rows, pendingInputRecord{
					ID:        record.ID,
					SessionID: sessionID,
					Position:  lastPosition + int64(index) + 1,
					Role:      string(record.Role),
					Parts:     parts,
					Source:    string(source),
					CreatedAt: inLocation(record.CreatedAt, s.location),
				})
			}
			if err := tx.Create(&rows).Error; err != nil {
				return fmt.Errorf("append pending inputs: %w", err)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return assigned, nil
}

// List 按投递顺序返回会话的待处理输入。
func (s *PendingStore) List(
	ctx context.Context,
	sessionID string,
) ([]convmessage.Message, error) {
	var rows []pendingInputRecord
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("position ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list pending inputs: %w", err)
	}
	messages := make([]convmessage.Message, 0, len(rows))
	for _, row := range rows {
		parts, err := unmarshalParts(row.Parts)
		if err != nil {
			return nil, fmt.Errorf("decode pending input %q: %w", row.ID, err)
		}
		source := convmessage.MessageSource{}
		if row.Source != "" {
			if err := json.Unmarshal([]byte(row.Source), &source); err != nil {
				return nil, fmt.Errorf("decode pending source %q: %w", row.ID, err)
			}
		}
		messages = append(messages, convmessage.Message{
			ID:        row.ID,
			SessionID: row.SessionID,
			Role:      convmessage.Role(row.Role),
			Parts:     parts,
			Source:    source,
			CreatedAt: inLocation(row.CreatedAt, s.location),
		})
	}
	return messages, nil
}
