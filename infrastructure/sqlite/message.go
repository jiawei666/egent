package sqlite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	convhistory "github.com/jiawei666/egent/domain/conversation/history"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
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
	Type convmessage.PartType `json:"type"`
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
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	if len(messages) == 0 {
		return messages, nil
	}

	var assigned []convmessage.Message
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
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	var assigned []convmessage.Message
	err := s.db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{NewDB: true})
		tx, err := beginMessageAppend(ctx, conn)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		assigned, err = insertMessages(tx, s.location, messages)
		if err != nil {
			return err
		}
		if err := tx.Commit().Error; err != nil {
			return fmt.Errorf("commit append messages: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return assigned, nil
}

// beginMessageAppend 在原有等待预算内分段获取写锁，驱动在 BEGIN IMMEDIATE 期间不会响应取消。
// conn 必须绑定单一物理连接，取得写锁或放弃等待时立即恢复该连接的忙等待设置。
func beginMessageAppend(ctx context.Context, conn *gorm.DB) (*gorm.DB, error) {
	var timeout int
	if err := conn.Raw("PRAGMA busy_timeout").Scan(&timeout).Error; err != nil {
		return nil, err
	}
	const interval = 100
	settings := context.WithoutCancel(ctx)
	if timeout > interval {
		if err := conn.WithContext(settings).Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", interval)).Error; err != nil {
			return nil, err
		}
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Millisecond)
	var tx *gorm.DB
	for {
		tx = conn.Begin()
		if !isBusyError(tx.Error) || ctx.Err() != nil || !time.Now().Before(deadline) {
			break
		}
	}
	if timeout > interval {
		target := conn
		if tx.Error == nil {
			target = tx
		}
		if err := target.WithContext(settings).Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", timeout)).Error; err != nil {
			if tx.Error == nil {
				tx.Rollback()
			}
			return nil, fmt.Errorf("restore sqlite busy timeout: %w", err)
		}
	}
	if tx.Error != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("begin append messages: %w", tx.Error)
	}
	return tx, nil
}

// insertMessages 在调用方持有写锁的事务内分配标识与序号并写入，不自行提交。
//
// 轮次接受事务与轮内追加共用它：接受的初始输入和之后的消息走同一套序号规则。
func insertMessages(
	tx *gorm.DB,
	location *time.Location,
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	lastSequence := func(sessionID string) (int64, error) {
		var sequence int64
		err := tx.Model(&messageRecord{}).
			Where("session_id = ?", sessionID).
			Select("COALESCE(MAX(sequence), 0)").
			Scan(&sequence).Error
		return sequence, err
	}
	assigned, err := convhistory.Assign(messages, lastSequence, func() string {
		return newRecordID("message")
	}, time.Now)
	if err != nil {
		return nil, err
	}
	// SQLite 的 DATETIME 只保留微秒。分配阶段就把时间对齐到存储精度与库时区，
	// 让返回值与重载结果逐字段相等，调用方不必区分“刚写的”和“读回的”。
	for index := range assigned {
		assigned[index].CreatedAt = inLocation(assigned[index].CreatedAt.Truncate(time.Microsecond), location)
	}
	rows := make([]messageRecord, 0, len(assigned))
	for _, message := range assigned {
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
			CreatedAt:    inLocation(message.CreatedAt, location),
		})
	}

	if err := tx.Create(&rows).Error; err != nil {
		return nil, fmt.Errorf("append messages: %w", err)
	}
	return assigned, nil
}

// List 按会话内序号顺序读取全部原始消息。
func (s *MessageStore) List(ctx context.Context, sessionID string) ([]convmessage.Message, error) {
	var rows []messageRecord
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("sequence ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}

	return domainMessages(rows, s.location)
}

// domainMessages 把消息行按原顺序解码为领域消息。
func domainMessages(
	rows []messageRecord,
	location *time.Location,
) ([]convmessage.Message, error) {
	messages := make([]convmessage.Message, 0, len(rows))
	for _, row := range rows {
		message, err := domainMessage(row, location)
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, nil
}

// domainMessage 把单行消息解码为领域消息。
func domainMessage(row messageRecord, location *time.Location) (convmessage.Message, error) {
	parts, err := unmarshalParts(row.Parts)
	if err != nil {
		return convmessage.Message{}, fmt.Errorf("decode message %q: %w", row.ID, err)
	}
	source := convmessage.MessageSource{}
	if row.Source != "" {
		if err := json.Unmarshal([]byte(row.Source), &source); err != nil {
			return convmessage.Message{}, fmt.Errorf("decode message source %q: %w", row.ID, err)
		}
	}
	return convmessage.Message{
		ID:           row.ID,
		SessionID:    row.SessionID,
		TurnID:       row.TurnID,
		TurnSequence: row.TurnSequence,
		StepSeq:      row.StepSeq,
		Sequence:     row.Sequence,
		Role:         convmessage.Role(row.Role),
		Parts:        parts,
		Source:       source,
		CreatedAt:    inLocation(row.CreatedAt, location),
	}, nil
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
func marshalParts(parts []convmessage.ContentPart) (string, error) {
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
func unmarshalParts(data string) ([]convmessage.ContentPart, error) {
	if data == "" || data == "null" {
		return nil, nil
	}

	var records []partRecord
	if err := json.Unmarshal([]byte(data), &records); err != nil {
		return nil, fmt.Errorf("unmarshal message parts: %w", err)
	}

	parts := make([]convmessage.ContentPart, 0, len(records))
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
func toPartRecords(parts []convmessage.ContentPart) ([]partRecord, error) {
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
func fromPartRecords(records []partRecord) ([]convmessage.ContentPart, error) {
	if len(records) == 0 {
		return nil, nil
	}
	parts := make([]convmessage.ContentPart, 0, len(records))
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
func toPartRecord(part convmessage.ContentPart) (partRecord, error) {
	switch value := part.(type) {
	case nil:
		return partRecord{}, fmt.Errorf("content part is nil")
	case convmessage.TextPart:
		text := value.Text
		return partRecord{Type: convmessage.PartTypeText, Text: &text}, nil
	case *convmessage.TextPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		text := value.Text
		return partRecord{Type: convmessage.PartTypeText, Text: &text}, nil
	case convmessage.ImagePart:
		return partRecord{
			Type:    convmessage.PartTypeImage,
			URL:     value.URL,
			AltText: value.AltText,
		}, nil
	case *convmessage.ImagePart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:    convmessage.PartTypeImage,
			URL:     value.URL,
			AltText: value.AltText,
		}, nil
	case convmessage.DocumentPart:
		return partRecord{
			Type:       convmessage.PartTypeDocument,
			URL:        value.URL,
			Base64Data: value.Base64Data,
			FileName:   value.FileName,
			MediaType:  value.MediaType,
		}, nil
	case *convmessage.DocumentPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:       convmessage.PartTypeDocument,
			URL:        value.URL,
			Base64Data: value.Base64Data,
			FileName:   value.FileName,
			MediaType:  value.MediaType,
		}, nil
	case convmessage.ToolCallPart:
		return partRecord{
			Type:      convmessage.PartTypeToolCall,
			CallID:    value.CallID,
			Name:      value.Name,
			Arguments: value.Arguments,
		}, nil
	case *convmessage.ToolCallPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:      convmessage.PartTypeToolCall,
			CallID:    value.CallID,
			Name:      value.Name,
			Arguments: value.Arguments,
		}, nil
	case convmessage.ToolResultPart:
		contentParts, err := toPartRecords(value.ContentParts)
		if err != nil {
			return partRecord{}, fmt.Errorf("tool result %q content parts: %w", value.CallID, err)
		}
		return partRecord{
			Type:         convmessage.PartTypeToolResult,
			CallID:       value.CallID,
			Content:      value.Content,
			ContentParts: contentParts,
			IsError:      value.IsError,
		}, nil
	case *convmessage.ToolResultPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		contentParts, err := toPartRecords(value.ContentParts)
		if err != nil {
			return partRecord{}, fmt.Errorf("tool result %q content parts: %w", value.CallID, err)
		}
		return partRecord{
			Type:         convmessage.PartTypeToolResult,
			CallID:       value.CallID,
			Content:      value.Content,
			ContentParts: contentParts,
			IsError:      value.IsError,
		}, nil
	case convmessage.ReasoningPart:
		return partRecord{
			Type:         convmessage.PartTypeReasoning,
			Content:      value.Content,
			Provider:     value.Provider,
			ProviderData: value.ProviderData,
		}, nil
	case *convmessage.ReasoningPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		return partRecord{
			Type:         convmessage.PartTypeReasoning,
			Content:      value.Content,
			Provider:     value.Provider,
			ProviderData: value.ProviderData,
		}, nil
	case convmessage.WebSearchPart:
		record := newWebSearchRecord(value)
		return partRecord{Type: convmessage.PartTypeWebSearch, WebSearch: &record}, nil
	case *convmessage.WebSearchPart:
		if value == nil {
			return partRecord{}, fmt.Errorf("content part is nil")
		}
		record := newWebSearchRecord(*value)
		return partRecord{Type: convmessage.PartTypeWebSearch, WebSearch: &record}, nil
	default:
		return partRecord{}, fmt.Errorf("unsupported content part: %T", part)
	}
}

// fromPartRecord 将持久化记录恢复为具体领域分段。
func fromPartRecord(record partRecord) (convmessage.ContentPart, error) {
	switch record.Type {
	case convmessage.PartTypeText:
		if record.Text == nil {
			return nil, fmt.Errorf("text part is missing text")
		}
		return convmessage.TextPart{Text: *record.Text}, nil
	case convmessage.PartTypeImage:
		return convmessage.ImagePart{
			URL:     record.URL,
			AltText: record.AltText,
		}, nil
	case convmessage.PartTypeDocument:
		return convmessage.DocumentPart{
			URL:        record.URL,
			Base64Data: record.Base64Data,
			FileName:   record.FileName,
			MediaType:  record.MediaType,
		}, nil
	case convmessage.PartTypeToolCall:
		return convmessage.ToolCallPart{
			CallID:    record.CallID,
			Name:      record.Name,
			Arguments: record.Arguments,
		}, nil
	case convmessage.PartTypeToolResult:
		contentParts, err := fromPartRecords(record.ContentParts)
		if err != nil {
			return nil, fmt.Errorf("tool result %q content parts: %w", record.CallID, err)
		}
		return convmessage.ToolResultPart{
			CallID:       record.CallID,
			Content:      record.Content,
			ContentParts: contentParts,
			IsError:      record.IsError,
		}, nil
	case convmessage.PartTypeReasoning:
		return convmessage.ReasoningPart{
			Content:      record.Content,
			Provider:     record.Provider,
			ProviderData: record.ProviderData,
		}, nil
	case convmessage.PartTypeWebSearch:
		return webSearchPartFromRecord(record.WebSearch), nil
	default:
		return nil, fmt.Errorf("unsupported content part type: %q", record.Type)
	}
}

// newWebSearchRecord 把领域搜索分段转换为持久化记录。
func newWebSearchRecord(part convmessage.WebSearchPart) webSearchRecord {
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
func webSearchPartFromRecord(record *webSearchRecord) convmessage.WebSearchPart {
	if record == nil {
		return convmessage.WebSearchPart{}
	}
	part := convmessage.WebSearchPart{
		CallID:   record.CallID,
		Query:    record.Query,
		Status:   record.Status,
		Provider: record.Provider,
		Results:  make([]convmessage.WebSearchResult, 0, len(record.Results)),
	}
	for _, result := range record.Results {
		part.Results = append(part.Results, convmessage.WebSearchResult{
			URL:     result.URL,
			Title:   result.Title,
			Snippet: result.Snippet,
			PageAge: result.PageAge,
		})
	}
	return part
}
