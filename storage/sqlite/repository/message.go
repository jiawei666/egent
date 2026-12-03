package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
	"gorm.io/gorm"
)

// MessageStore 负责只追加消息表的读写。
type MessageStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewMessageStore 创建消息仓储。
func NewMessageStore(db *gorm.DB, location *time.Location) *MessageStore {
	return &MessageStore{
		db:       db,
		location: location,
	}
}

// messageRecord 是 messages 表的行映射。
type messageRecord struct {
	// ID 是消息主键。
	ID string `gorm:"column:id;primaryKey;type:text"`
	// SessionID 是消息所属会话标识。
	SessionID string `gorm:"column:session_id;not null;index"`
	// TurnID 是消息所属轮次标识。
	TurnID string `gorm:"column:turn_id;not null;default:''"`
	// TurnSequence 是消息所属轮次序号。
	TurnSequence uint64 `gorm:"column:turn_sequence;not null;default:0"`
	// StepSeq 是产生或消费消息的模型步骤序号。
	StepSeq int `gorm:"column:step_seq;not null;default:0"`
	// Sequence 是消息在会话内的单调递增可见序号。
	Sequence int64 `gorm:"column:sequence;not null"`
	// Role 是消息角色。
	Role string `gorm:"column:role;not null"`
	// Parts 是 JSON 编码的消息分段。
	Parts string `gorm:"column:parts;not null"`
	// Source 是 JSON 编码的消息来源。
	Source string `gorm:"column:source;not null;default:'{}'"`
	// CreatedAt 是消息创建时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName 返回消息记录对应的数据库表名。
func (messageRecord) TableName() string {
	return "messages"
}

// partRecord 是消息分段的 JSON 存储形态。
type partRecord struct {
	// Type 是分段类型。
	Type domain.PartType `json:"type"`
	// Text 是文本分段内容；指针用于区分空文本和缺失文本。
	Text *string `json:"text,omitempty"`
	// URL 是图片或文档分段保存的远程地址或图片 data URL。
	URL string `json:"url,omitempty"`
	// Base64Data 是文档分段保存的 base64 编码内容。
	Base64Data string `json:"base64_data,omitempty"`
	// FileName 是文档分段的文件名。
	FileName string `json:"file_name,omitempty"`
	// MediaType 是文档分段的 MIME 类型。
	MediaType string `json:"media_type,omitempty"`
	// AltText 是图片替代文本。
	AltText string `json:"alt_text,omitempty"`
	// CallID 是工具调用或工具结果的关联标识。
	CallID string `json:"call_id,omitempty"`
	// Name 是工具名称。
	Name string `json:"name,omitempty"`
	// Arguments 是工具调用的原始 JSON 参数。
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// Content 是工具结果或推理正文。
	Content string `json:"content,omitempty"`
	// IsError 表示工具结果是否失败。
	IsError bool `json:"is_error,omitempty"`
	// Provider 是推理分段的提供商标识。
	Provider string `json:"provider,omitempty"`
	// ContentParts 是工具结果附带的图片或文档分段。
	ContentParts []partRecord `json:"content_parts,omitempty"`
	// ProviderData 是推理分段的提供商原始 JSON。
	ProviderData json.RawMessage `json:"provider_data,omitempty"`
	// WebSearch 是服务端联网搜索分段的归一化数据。
	WebSearch *webSearchRecord `json:"web_search,omitempty"`
}

// webSearchRecord 是联网搜索分段的 JSON 存储形态。
type webSearchRecord struct {
	// CallID 是提供商分配的服务端搜索调用标识。
	CallID string `json:"call_id,omitempty"`
	// Query 是本次搜索使用的查询。
	Query string `json:"query,omitempty"`
	// Status 是提供商报告的搜索状态。
	Status string `json:"status,omitempty"`
	// Results 是归一化后的搜索结果。
	Results []webSearchResultRecord `json:"results,omitempty"`
	// Provider 是执行搜索的提供商标识。
	Provider string `json:"provider,omitempty"`
}

// webSearchResultRecord 是单条联网搜索结果的 JSON 存储形态。
type webSearchResultRecord struct {
	// URL 是结果链接。
	URL string `json:"url,omitempty"`
	// Title 是结果标题。
	Title string `json:"title,omitempty"`
	// Snippet 是结果摘要。
	Snippet string `json:"snippet,omitempty"`
	// PageAge 是结果页面的发布或更新时间描述。
	PageAge string `json:"page_age,omitempty"`
}

// Append 在单个事务内为消息分配标识和会话内序号，然后批量写入。
// 事务遇到 SQLITE_BUSY 时整体重试，避免并发进程写入时整条轮次直接失败。
func (s *MessageStore) Append(
	ctx context.Context,
	messages []domain.Message,
) ([]domain.Message, error) {
	if len(messages) == 0 {
		return messages, nil
	}

	var assigned []domain.Message
	err := withBusyRetry(ctx, func() error {
		appended, err := s.appendOnce(ctx, messages)
		if err != nil {
			return err
		}
		assigned = appended
		return nil
	})
	if err != nil {
		return nil, err
	}
	return assigned, nil
}

// appendOnce 在单个事务内完成一次消息写入尝试。
func (s *MessageStore) appendOnce(
	ctx context.Context,
	messages []domain.Message,
) ([]domain.Message, error) {
	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return nil, fmt.Errorf("begin append messages: %w", tx.Error)
	}
	defer func() {
		_ = tx.Rollback().Error
	}()

	assigned := make([]domain.Message, len(messages))
	rows := make([]messageRecord, 0, len(messages))
	lastSequence := make(map[string]int64)
	for index, message := range messages {
		if message.SessionID == "" {
			return nil, fmt.Errorf("append message: session id is required")
		}
		if message.ID == "" {
			message.ID = newRecordID("message")
		}
		if message.CreatedAt.IsZero() {
			message.CreatedAt = time.Now()
		}
		if message.Sequence <= 0 {
			maxSequence, ok := lastSequence[message.SessionID]
			if !ok {
				if err := tx.Model(&messageRecord{}).
					Where("session_id = ?", message.SessionID).
					Select("COALESCE(MAX(sequence), 0)").
					Scan(&maxSequence).Error; err != nil {
					return nil, fmt.Errorf("next message sequence: %w", err)
				}
			}
			message.Sequence = maxSequence + 1
		}
		lastSequence[message.SessionID] = message.Sequence
		assigned[index] = message

		parts, err := marshalParts(message.Parts)
		if err != nil {
			return nil, err
		}
		source, err := json.Marshal(message.Source)
		if err != nil {
			return nil, fmt.Errorf("marshal message source: %w", err)
		}
		rows = append(rows, messageRecord{
			ID:           message.ID,
			SessionID:    message.SessionID,
			TurnID:       message.TurnID,
			TurnSequence: message.TurnSequence,
			StepSeq:      message.StepSeq,
			Sequence:     message.Sequence,
			Role:         string(message.Role),
			Parts:        parts,
			Source:       string(source),
			CreatedAt:    inLocation(message.CreatedAt, s.location),
		})
	}

	if err := tx.Create(&rows).Error; err != nil {
		return nil, fmt.Errorf("append messages: %w", err)
	}
	if err := tx.Commit().Error; err != nil {
		return nil, fmt.Errorf("commit append messages: %w", err)
	}
	return assigned, nil
}

// List 按会话内序号顺序读取全部原始消息。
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
		source := domain.MessageSource{}
		if row.Source != "" {
			if err := json.Unmarshal([]byte(row.Source), &source); err != nil {
				return nil, fmt.Errorf("decode message source %q: %w", row.ID, err)
			}
		}
		messages = append(messages, domain.Message{
			ID:           row.ID,
			SessionID:    row.SessionID,
			TurnID:       row.TurnID,
			TurnSequence: row.TurnSequence,
			StepSeq:      row.StepSeq,
			Sequence:     row.Sequence,
			Role:         domain.Role(row.Role),
			Parts:        parts,
			Source:       source,
			CreatedAt:    inLocation(row.CreatedAt, s.location),
		})
	}
	return messages, nil
}

// newRecordID 生成带前缀的随机记录标识，随机源失败时回退到时间戳。
func newRecordID(prefix string) string {
	var value [12]byte
	if _, err := rand.Read(value[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(value[:])
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

// marshalParts 把领域内容分段编码为 JSON 字符串。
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

// unmarshalParts 把 JSON 存储内容解码为领域内容分段。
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

// toPartRecords 把一组领域分段编码为 JSON 存储形态。
func toPartRecords(parts []domain.ContentPart) ([]partRecord, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	records := make([]partRecord, 0, len(parts))
	for _, part := range parts {
		record, err := toPartRecord(part)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

// fromPartRecords 把 JSON 存储形态恢复为一组领域分段。
func fromPartRecords(records []partRecord) ([]domain.ContentPart, error) {
	if len(records) == 0 {
		return nil, nil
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

// toPartRecord 将具体领域分段转换为可持久化记录。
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
			URL:     value.URL,
			AltText: value.AltText,
		}, nil
	case *domain.ImagePart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:    domain.PartTypeImage,
			URL:     value.URL,
			AltText: value.AltText,
		}, nil
	case domain.DocumentPart:
		return partRecord{
			Type:       domain.PartTypeDocument,
			URL:        value.URL,
			Base64Data: value.Base64Data,
			FileName:   value.FileName,
			MediaType:  value.MediaType,
		}, nil
	case *domain.DocumentPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:       domain.PartTypeDocument,
			URL:        value.URL,
			Base64Data: value.Base64Data,
			FileName:   value.FileName,
			MediaType:  value.MediaType,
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
		contentParts, err := toPartRecords(value.ContentParts)
		if err != nil {
			return partRecord{}, fmt.Errorf("tool result %q content parts: %w", value.CallID, err)
		}
		return partRecord{
			Type:         domain.PartTypeToolResult,
			CallID:       value.CallID,
			Content:      value.Content,
			ContentParts: contentParts,
			IsError:      value.IsError,
		}, nil
	case *domain.ToolResultPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		contentParts, err := toPartRecords(value.ContentParts)
		if err != nil {
			return partRecord{}, fmt.Errorf("tool result %q content parts: %w", value.CallID, err)
		}
		return partRecord{
			Type:         domain.PartTypeToolResult,
			CallID:       value.CallID,
			Content:      value.Content,
			ContentParts: contentParts,
			IsError:      value.IsError,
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
	case domain.WebSearchPart:
		record := newWebSearchRecord(value)
		return partRecord{Type: domain.PartTypeWebSearch, WebSearch: &record}, nil
	case *domain.WebSearchPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		record := newWebSearchRecord(*value)
		return partRecord{Type: domain.PartTypeWebSearch, WebSearch: &record}, nil
	default:
		return partRecord{}, fmt.Errorf("unsupported content part: %T", part)
	}
}

// fromPartRecord 将持久化记录恢复为具体领域分段。
func fromPartRecord(record partRecord) (domain.ContentPart, error) {
	switch record.Type {
	case domain.PartTypeText:
		if record.Text == nil {
			return nil, fmt.Errorf("text part is missing text")
		}
		return domain.TextPart{Text: *record.Text}, nil
	case domain.PartTypeImage:
		return domain.ImagePart{
			URL:     record.URL,
			AltText: record.AltText,
		}, nil
	case domain.PartTypeDocument:
		return domain.DocumentPart{
			URL:        record.URL,
			Base64Data: record.Base64Data,
			FileName:   record.FileName,
			MediaType:  record.MediaType,
		}, nil
	case domain.PartTypeToolCall:
		return domain.ToolCallPart{
			CallID:    record.CallID,
			Name:      record.Name,
			Arguments: record.Arguments,
		}, nil
	case domain.PartTypeToolResult:
		contentParts, err := fromPartRecords(record.ContentParts)
		if err != nil {
			return nil, fmt.Errorf("tool result %q content parts: %w", record.CallID, err)
		}
		return domain.ToolResultPart{
			CallID:       record.CallID,
			Content:      record.Content,
			ContentParts: contentParts,
			IsError:      record.IsError,
		}, nil
	case domain.PartTypeReasoning:
		return domain.ReasoningPart{
			Content:      record.Content,
			Provider:     record.Provider,
			ProviderData: record.ProviderData,
		}, nil
	case domain.PartTypeWebSearch:
		return webSearchPartFromRecord(record.WebSearch), nil
	default:
		return nil, fmt.Errorf("unsupported content part type: %q", record.Type)
	}
}

// newWebSearchRecord 把领域搜索分段转换为持久化记录。
func newWebSearchRecord(part domain.WebSearchPart) webSearchRecord {
	record := webSearchRecord{
		CallID:   part.CallID,
		Query:    part.Query,
		Status:   part.Status,
		Results:  make([]webSearchResultRecord, 0, len(part.Results)),
		Provider: part.Provider,
	}
	for _, result := range part.Results {
		record.Results = append(record.Results, webSearchResultRecord{
			URL:     result.URL,
			Title:   result.Title,
			Snippet: result.Snippet,
			PageAge: result.PageAge,
		})
	}
	return record
}

// webSearchPartFromRecord 把持久化记录恢复为领域搜索分段。
func webSearchPartFromRecord(record *webSearchRecord) domain.WebSearchPart {
	if record == nil {
		return domain.WebSearchPart{}
	}
	part := domain.WebSearchPart{
		CallID:   record.CallID,
		Query:    record.Query,
		Status:   record.Status,
		Provider: record.Provider,
		Results:  make([]domain.WebSearchResult, 0, len(record.Results)),
	}
	for _, result := range record.Results {
		part.Results = append(part.Results, domain.WebSearchResult{
			URL:     result.URL,
			Title:   result.Title,
			Snippet: result.Snippet,
			PageAge: result.PageAge,
		})
	}
	return part
}
