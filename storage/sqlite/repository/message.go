package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
	"gorm.io/gorm"
)

type MessageStore struct {
	db       *gorm.DB
	location *time.Location
}

func NewMessageStore(db *gorm.DB, location *time.Location) *MessageStore {
	return &MessageStore{
		db:       db,
		location: location,
	}
}

type messageRecord struct {
	ID        string    `gorm:"column:id;primaryKey;type:text"`
	SessionID string    `gorm:"column:session_id;not null;index"`
	Sequence  int64     `gorm:"column:sequence;not null"`
	Role      string    `gorm:"column:role;not null"`
	Parts     string    `gorm:"column:parts;not null"`
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

func (messageRecord) TableName() string {
	return "messages"
}

type partRecord struct {
	Type         domain.PartType `json:"type"`
	Text         *string         `json:"text,omitempty"`
	AssetID      string          `json:"asset_id,omitempty"`
	AltText      string          `json:"alt_text,omitempty"`
	FileName     string          `json:"file_name,omitempty"`
	MediaType    string          `json:"media_type,omitempty"`
	CallID       string          `json:"call_id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Arguments    json.RawMessage `json:"arguments,omitempty"`
	Content      string          `json:"content,omitempty"`
	IsError      bool            `json:"is_error,omitempty"`
	Provider     string          `json:"provider,omitempty"`
	ProviderData json.RawMessage `json:"provider_data,omitempty"`
}

func (s *MessageStore) Append(ctx context.Context, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}

	rows := make([]messageRecord, 0, len(messages))
	for _, message := range messages {
		parts, err := marshalParts(message.Parts)
		if err != nil {
			return err
		}
		rows = append(rows, messageRecord{
			ID:        message.ID,
			SessionID: message.SessionID,
			Sequence:  message.Sequence,
			Role:      string(message.Role),
			Parts:     parts,
			CreatedAt: inLocation(message.CreatedAt, s.location),
		})
	}

	if err := s.db.WithContext(ctx).Create(&rows).Error; err != nil {
		return fmt.Errorf("append messages: %w", err)
	}
	return nil
}

func (s *MessageStore) List(ctx context.Context, sessionID string) ([]domain.Message, error) {
	var rows []messageRecord
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("sequence ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}

	messages := make([]domain.Message, 0, len(rows))
	for _, row := range rows {
		parts, err := unmarshalParts(row.Parts)
		if err != nil {
			return nil, fmt.Errorf("decode message %q: %w", row.ID, err)
		}
		messages = append(messages, domain.Message{
			ID:        row.ID,
			SessionID: row.SessionID,
			Sequence:  row.Sequence,
			Role:      domain.Role(row.Role),
			Parts:     parts,
			CreatedAt: inLocation(row.CreatedAt, s.location),
		})
	}
	return messages, nil
}

func marshalParts(parts []domain.ContentPart) (string, error) {
	records := make([]partRecord, 0, len(parts))
	for _, part := range parts {
		record, err := toPartRecord(part)
		if err != nil {
			return "", err
		}
		records = append(records, record)
	}

	data, err := json.Marshal(records)
	if err != nil {
		return "", fmt.Errorf("marshal message parts: %w", err)
	}
	return string(data), nil
}

func unmarshalParts(data string) ([]domain.ContentPart, error) {
	if data == "" || data == "null" {
		return nil, nil
	}

	var records []partRecord
	if err := json.Unmarshal([]byte(data), &records); err != nil {
		return nil, fmt.Errorf("unmarshal message parts: %w", err)
	}

	parts := make([]domain.ContentPart, 0, len(records))
	for _, record := range records {
		part, err := fromPartRecord(record)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	return parts, nil
}

func toPartRecord(part domain.ContentPart) (partRecord, error) {
	switch value := part.(type) {
	case nil:
		return partRecord{}, fmt.Errorf("content part is nil")
	case domain.TextPart:
		text := value.Text
		return partRecord{Type: domain.PartTypeText, Text: &text}, nil
	case *domain.TextPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		text := value.Text
		return partRecord{Type: domain.PartTypeText, Text: &text}, nil
	case domain.ImagePart:
		return partRecord{
			Type:    domain.PartTypeImage,
			AssetID: value.AssetID,
			AltText: value.AltText,
		}, nil
	case *domain.ImagePart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:    domain.PartTypeImage,
			AssetID: value.AssetID,
			AltText: value.AltText,
		}, nil
	case domain.FilePart:
		return partRecord{
			Type:      domain.PartTypeFile,
			AssetID:   value.AssetID,
			FileName:  value.FileName,
			MediaType: value.MediaType,
		}, nil
	case *domain.FilePart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:      domain.PartTypeFile,
			AssetID:   value.AssetID,
			FileName:  value.FileName,
			MediaType: value.MediaType,
		}, nil
	case domain.ToolCallPart:
		return partRecord{
			Type:      domain.PartTypeToolCall,
			CallID:    value.CallID,
			Name:      value.Name,
			Arguments: value.Arguments,
		}, nil
	case *domain.ToolCallPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:      domain.PartTypeToolCall,
			CallID:    value.CallID,
			Name:      value.Name,
			Arguments: value.Arguments,
		}, nil
	case domain.ToolResultPart:
		return partRecord{
			Type:    domain.PartTypeToolResult,
			CallID:  value.CallID,
			Content: value.Content,
			IsError: value.IsError,
		}, nil
	case *domain.ToolResultPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:    domain.PartTypeToolResult,
			CallID:  value.CallID,
			Content: value.Content,
			IsError: value.IsError,
		}, nil
	case domain.ReasoningPart:
		return partRecord{
			Type:         domain.PartTypeReasoning,
			Content:      value.Content,
			Provider:     value.Provider,
			ProviderData: value.ProviderData,
		}, nil
	case *domain.ReasoningPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:         domain.PartTypeReasoning,
			Content:      value.Content,
			Provider:     value.Provider,
			ProviderData: value.ProviderData,
		}, nil
	default:
		return partRecord{}, fmt.Errorf("unsupported content part: %T", part)
	}
}

func fromPartRecord(record partRecord) (domain.ContentPart, error) {
	switch record.Type {
	case domain.PartTypeText:
		if record.Text == nil {
			return nil, fmt.Errorf("text part is missing text")
		}
		return domain.TextPart{Text: *record.Text}, nil
	case domain.PartTypeImage:
		return domain.ImagePart{
			AssetID: record.AssetID,
			AltText: record.AltText,
		}, nil
	case domain.PartTypeFile:
		return domain.FilePart{
			AssetID:   record.AssetID,
			FileName:  record.FileName,
			MediaType: record.MediaType,
		}, nil
	case domain.PartTypeToolCall:
		return domain.ToolCallPart{
			CallID:    record.CallID,
			Name:      record.Name,
			Arguments: record.Arguments,
		}, nil
	case domain.PartTypeToolResult:
		return domain.ToolResultPart{
			CallID:  record.CallID,
			Content: record.Content,
			IsError: record.IsError,
		}, nil
	case domain.PartTypeReasoning:
		return domain.ReasoningPart{
			Content:      record.Content,
			Provider:     record.Provider,
			ProviderData: record.ProviderData,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported content part type: %q", record.Type)
	}
}
