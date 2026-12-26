package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// CompactionStore 负责上下文压缩检查点表的读写。
type CompactionStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewCompactionStore 创建压缩检查点仓储。
func NewCompactionStore(db *gorm.DB, location *time.Location) *CompactionStore {
	return &CompactionStore{
		db:       db,
		location: location,
	}
}

// compactionRecord 是 context_compactions 表的行映射。
type compactionRecord struct {
	// ID 是压缩检查点主键。
	ID string `gorm:"column:id;primaryKey;type:text"`
	// SessionID 是检查点所属会话标识。
	SessionID string `gorm:"column:session_id;not null;index"`
	// TurnID 是触发压缩的轮次标识。
	TurnID string `gorm:"column:turn_id;not null;default:''"`
	// TurnSequence 是触发压缩的轮次序号。
	TurnSequence uint64 `gorm:"column:turn_sequence;not null;default:0"`
	// StartSequence 是被遮蔽范围的起始消息序号。
	StartSequence int64 `gorm:"column:start_sequence;not null;default:0"`
	// EndSequence 是被遮蔽范围的结束消息序号。
	EndSequence int64 `gorm:"column:end_sequence;not null;default:0"`
	// ShadowedMessageIDs 是 JSON 编码的被遮蔽消息标识列表。
	ShadowedMessageIDs string `gorm:"column:shadowed_message_ids;not null;default:'[]'"`
	// Summary 是摘要正文。
	Summary string `gorm:"column:summary;not null"`
	// SummaryMessageID 是投影到上下文中的摘要消息标识。
	SummaryMessageID string `gorm:"column:summary_message_id;not null"`
	// SummaryMessageParts 是 JSON 编码的摘要消息分段。
	SummaryMessageParts string `gorm:"column:summary_message_parts;not null"`
	// SummaryMessageSource 是 JSON 编码的摘要消息来源。
	SummaryMessageSource string `gorm:"column:summary_message_source;not null;default:'{}'"`
	// SummaryMessageCreated 是摘要消息创建时间。
	SummaryMessageCreated time.Time `gorm:"column:summary_message_created_at;not null"`
	// BeforeTokens 是压缩前估算 token 数。
	BeforeTokens int `gorm:"column:before_tokens;not null;default:0"`
	// AfterTokens 是摘要的估算 token 数。
	AfterTokens int `gorm:"column:after_tokens;not null;default:0"`
	// Model 是生成摘要的模型标识。
	Model string `gorm:"column:model;not null;default:''"`
	// Usage 是 JSON 编码的摘要模型用量。
	Usage string `gorm:"column:usage;not null;default:'{}'"`
	// CreatedAt 是检查点创建时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName 返回压缩检查点记录对应的数据库表名。
func (compactionRecord) TableName() string {
	return "context_compactions"
}

// Append 保存一个压缩检查点及其摘要消息投影。
func (s *CompactionStore) Append(
	ctx context.Context,
	compaction modelcontext.ContextCompaction,
) error {
	if compaction.SessionID == "" {
		return fmt.Errorf("append compaction: session id is required")
	}
	if compaction.ID == "" {
		compaction.ID = newRecordID("compaction")
	}
	if compaction.SummaryMessage.ID == "" {
		compaction.SummaryMessage.ID = newRecordID("compaction_message")
	}
	if compaction.SummaryMessage.SessionID == "" {
		compaction.SummaryMessage.SessionID = compaction.SessionID
	}
	if compaction.SummaryMessage.Source.Kind == "" {
		compaction.SummaryMessage.Source.Kind = convmessage.MessageSourceCompaction
	}
	if compaction.CreatedAt.IsZero() {
		compaction.CreatedAt = time.Now()
	}
	if compaction.SummaryMessage.CreatedAt.IsZero() {
		compaction.SummaryMessage.CreatedAt = compaction.CreatedAt
	}

	parts, err := marshalParts(compaction.SummaryMessage.Parts)
	if err != nil {
		return fmt.Errorf("marshal compaction summary: %w", err)
	}
	source, err := json.Marshal(compaction.SummaryMessage.Source)
	if err != nil {
		return fmt.Errorf("marshal compaction source: %w", err)
	}
	shadowed, err := json.Marshal(compaction.ShadowedMessageIDs)
	if err != nil {
		return fmt.Errorf("marshal compaction shadowed ids: %w", err)
	}
	usage, err := json.Marshal(compaction.Usage)
	if err != nil {
		return fmt.Errorf("marshal compaction usage: %w", err)
	}

	row := compactionRecord{
		ID:                    compaction.ID,
		SessionID:             compaction.SessionID,
		TurnID:                compaction.TurnID,
		TurnSequence:          compaction.TurnSequence,
		StartSequence:         compaction.StartSequence,
		EndSequence:           compaction.EndSequence,
		ShadowedMessageIDs:    string(shadowed),
		Summary:               compaction.Summary,
		SummaryMessageID:      compaction.SummaryMessage.ID,
		SummaryMessageParts:   parts,
		SummaryMessageSource:  string(source),
		SummaryMessageCreated: inLocation(compaction.SummaryMessage.CreatedAt, s.location),
		BeforeTokens:          compaction.BeforeTokens,
		AfterTokens:           compaction.AfterTokens,
		Model:                 compaction.Model,
		Usage:                 string(usage),
		CreatedAt:             inLocation(compaction.CreatedAt, s.location),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return fmt.Errorf("append compaction: %w", err)
	}
	return nil
}

// List 按压缩范围和创建时间顺序读取会话的全部压缩检查点。
func (s *CompactionStore) List(
	ctx context.Context,
	sessionID string,
) ([]modelcontext.ContextCompaction, error) {
	var rows []compactionRecord
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("start_sequence ASC, created_at ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list compactions: %w", err)
	}

	compactions := make([]modelcontext.ContextCompaction, 0, len(rows))
	for _, row := range rows {
		parts, err := unmarshalParts(row.SummaryMessageParts)
		if err != nil {
			return nil, fmt.Errorf("decode compaction summary %q: %w", row.ID, err)
		}
		source := convmessage.MessageSource{}
		if row.SummaryMessageSource != "" {
			if err := json.Unmarshal([]byte(row.SummaryMessageSource), &source); err != nil {
				return nil, fmt.Errorf("decode compaction source %q: %w", row.ID, err)
			}
		}
		if source.Kind == "" {
			source.Kind = convmessage.MessageSourceCompaction
		}
		var shadowed []string
		if row.ShadowedMessageIDs != "" {
			if err := json.Unmarshal([]byte(row.ShadowedMessageIDs), &shadowed); err != nil {
				return nil, fmt.Errorf("decode compaction shadowed ids %q: %w", row.ID, err)
			}
		}
		usage := modelcontext.LLMUsage{}
		if row.Usage != "" {
			if err := json.Unmarshal([]byte(row.Usage), &usage); err != nil {
				return nil, fmt.Errorf("decode compaction usage %q: %w", row.ID, err)
			}
		}
		compactions = append(compactions, modelcontext.ContextCompaction{
			ID:           row.ID,
			SessionID:    row.SessionID,
			TurnID:       row.TurnID,
			TurnSequence: row.TurnSequence,
			Summary:      row.Summary,
			SummaryMessage: convmessage.Message{
				ID:           row.SummaryMessageID,
				SessionID:    row.SessionID,
				TurnID:       row.TurnID,
				TurnSequence: row.TurnSequence,
				Sequence:     row.StartSequence,
				Role:         convmessage.RoleUser,
				Parts:        parts,
				Source:       source,
				CreatedAt:    inLocation(row.SummaryMessageCreated, s.location),
			},
			ShadowedMessageIDs: shadowed,
			StartSequence:      row.StartSequence,
			EndSequence:        row.EndSequence,
			BeforeTokens:       row.BeforeTokens,
			AfterTokens:        row.AfterTokens,
			Model:              row.Model,
			Usage:              usage,
			CreatedAt:          inLocation(row.CreatedAt, s.location),
		})
	}
	return compactions, nil
}
