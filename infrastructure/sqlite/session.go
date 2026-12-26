package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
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
	// WorkingDir 是会话创建时的工作目录快照。
	WorkingDir string `gorm:"column:working_dir;not null;default:''"`
	// ParentSessionID 是子 Agent 会话的父会话标识。
	ParentSessionID string `gorm:"column:parent_session_id;not null;default:''"`
	// AgentType 是会话绑定的 Agent 类型。
	AgentType string `gorm:"column:agent_type;not null;default:''"`
	// ToolRefsJSON 是按顺序序列化的工具引用。
	ToolRefsJSON string `gorm:"column:tool_refs;not null;default:'[]'"`
	// InitialInstruction 是会话的基础系统指令。
	InitialInstruction string `gorm:"column:initial_instruction;not null;default:''"`
	// TurnCount 是已经分配的轮次数。
	TurnCount uint64 `gorm:"column:turn_count;not null;default:0"`
	// AnchorTokens 是最近一次真实请求的输入 token 数。
	AnchorTokens int `gorm:"column:context_anchor_tokens;not null;default:0"`
	// AnchorSequence 是该请求覆盖到的最后一条消息序号。
	AnchorSequence int64 `gorm:"column:context_anchor_sequence;not null;default:0"`
	// AnchorEnvelope 是该请求的信封指纹。
	AnchorEnvelope string `gorm:"column:context_anchor_envelope;not null;default:''"`
	// ClosedAt 是会话被关闭的时间；空值表示会话仍然可用。
	ClosedAt *time.Time `gorm:"column:closed_at"`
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
func (s *SessionStore) Create(ctx context.Context, session *agentsession.Session) error {
	if session == nil {
		return fmt.Errorf("session is nil")
	}
	toolRefs, err := marshalToolRefs(session.ToolRefs)
	if err != nil {
		return err
	}

	row := sessionRecord{
		ID:                 session.ID,
		Title:              session.Title,
		WorkingDir:         session.WorkingDir,
		ParentSessionID:    session.ParentSessionID,
		AgentType:          string(session.AgentType),
		ToolRefsJSON:       toolRefs,
		InitialInstruction: session.InitialInstruction,
		TurnCount:          session.TurnCount,
		AnchorTokens:       session.ContextAnchor.Tokens,
		AnchorSequence:     session.ContextAnchor.Sequence,
		AnchorEnvelope:     session.ContextAnchor.Envelope,
		ClosedAt:           optionalTime(session.ClosedAt, s.location),
		CreatedAt:          inLocation(session.CreatedAt, s.location),
		UpdatedAt:          inLocation(session.UpdatedAt, s.location),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// Get 按标识读取会话；不存在时返回统一的未找到错误。
func (s *SessionStore) Get(ctx context.Context, sessionID string) (*agentsession.Session, error) {
	var row sessionRecord
	if err := s.db.WithContext(ctx).
		Where("id = ?", sessionID).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrStorageNotFound
		}
		return nil, fmt.Errorf("get session: %w", err)
	}

	session, err := s.domainSession(row)
	if err != nil {
		return nil, err
	}
	return &session, nil
}

// List 按最近更新时间倒序返回会话。
func (s *SessionStore) List(
	ctx context.Context,
	limit int,
) ([]agentsession.Session, error) {
	query := s.db.WithContext(ctx).
		Order("updated_at DESC, created_at DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}

	var rows []sessionRecord
	if err := query.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	sessions := make([]agentsession.Session, 0, len(rows))
	for _, row := range rows {
		session, err := s.domainSession(row)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, nil
}

// ListChildren 按创建时间升序返回指定父会话下尚未关闭的子会话。
func (s *SessionStore) ListChildren(
	ctx context.Context,
	parentSessionID string,
) ([]agentsession.Session, error) {
	parentSessionID = strings.TrimSpace(parentSessionID)
	if parentSessionID == "" {
		return nil, fmt.Errorf("list child sessions: parent session id is required")
	}
	var rows []sessionRecord
	if err := s.db.WithContext(ctx).
		Where("parent_session_id = ? AND closed_at IS NULL", parentSessionID).
		Order("created_at ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list child sessions: %w", err)
	}
	sessions := make([]agentsession.Session, 0, len(rows))
	for _, row := range rows {
		session, err := s.domainSession(row)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, nil
}

// domainSession 把会话行转换为领域模型。
func (s *SessionStore) domainSession(row sessionRecord) (agentsession.Session, error) {
	toolRefs, err := unmarshalToolRefs(row.ToolRefsJSON)
	if err != nil {
		return agentsession.Session{}, err
	}
	return agentsession.Session{
		ID:                 row.ID,
		Title:              row.Title,
		WorkingDir:         row.WorkingDir,
		ParentSessionID:    row.ParentSessionID,
		AgentType:          agentsession.AgentType(row.AgentType),
		ToolRefs:           toolRefs,
		InitialInstruction: row.InitialInstruction,
		TurnCount:          row.TurnCount,
		ContextAnchor: modelcontext.ContextAnchor{
			Tokens:   row.AnchorTokens,
			Sequence: row.AnchorSequence,
			Envelope: row.AnchorEnvelope,
		},
		ClosedAt:  storedTime(row.ClosedAt, s.location),
		CreatedAt: inLocation(row.CreatedAt, s.location),
		UpdatedAt: inLocation(row.UpdatedAt, s.location),
	}, nil
}

// Close 标记会话已关闭；已经关闭时保持第一次关闭时间。
func (s *SessionStore) Close(
	ctx context.Context,
	sessionID string,
	closedAt time.Time,
) error {
	if sessionID == "" {
		return fmt.Errorf("close session: id is required")
	}
	result := s.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ? AND closed_at IS NULL", sessionID).
		Updates(map[string]any{
			"closed_at":  inLocation(closedAt, s.location),
			"updated_at": inLocation(time.Now(), s.location),
		})
	if result.Error != nil {
		return fmt.Errorf("close session: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var count int64
	if err := s.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", sessionID).
		Count(&count).Error; err != nil {
		return fmt.Errorf("check session: %w", err)
	}
	if count == 0 {
		return fmt.Errorf("%w: %s", apperrors.ErrStorageNotFound, sessionID)
	}
	return nil
}

// SaveContextAnchor 保存会话最近一次真实请求的用量锚。
func (s *SessionStore) SaveContextAnchor(
	ctx context.Context,
	sessionID string,
	anchor modelcontext.ContextAnchor,
) error {
	if sessionID == "" {
		return fmt.Errorf("save context anchor: id is required")
	}
	result := s.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", sessionID).
		Updates(map[string]any{
			"context_anchor_tokens":   anchor.Tokens,
			"context_anchor_sequence": anchor.Sequence,
			"context_anchor_envelope": anchor.Envelope,
		})
	if result.Error != nil {
		return fmt.Errorf("save context anchor: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		var count int64
		check := s.db.WithContext(ctx).
			Model(&sessionRecord{}).
			Where("id = ?", sessionID).
			Count(&count)
		if check.Error != nil {
			return fmt.Errorf("check session: %w", check.Error)
		}
		if count == 0 {
			return fmt.Errorf("%w: %s", apperrors.ErrStorageNotFound, sessionID)
		}
	}
	return nil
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

// optionalTime 把可选时间转换为数据库值；零值写为 NULL。
func optionalTime(value time.Time, location *time.Location) *time.Time {
	if value.IsZero() {
		return nil
	}
	converted := inLocation(value, location)
	return &converted
}

// storedTime 把数据库中的可选时间转换为领域值。
func storedTime(value *time.Time, location *time.Location) time.Time {
	if value == nil {
		return time.Time{}
	}
	return inLocation(*value, location)
}

// marshalToolRefs 把工具引用序列化为数据库中的 JSON 文本。
func marshalToolRefs(tools []agentsession.ToolRef) (string, error) {
	if len(tools) == 0 {
		return "[]", nil
	}
	data, err := json.Marshal(tools)
	if err != nil {
		return "", fmt.Errorf("marshal tool refs: %w", err)
	}
	return string(data), nil
}

// unmarshalToolRefs 从数据库 JSON 文本恢复工具引用。
func unmarshalToolRefs(data string) ([]agentsession.ToolRef, error) {
	if data == "" || data == "null" {
		return nil, nil
	}
	var tools []agentsession.ToolRef
	if err := json.Unmarshal([]byte(data), &tools); err != nil {
		return nil, fmt.Errorf("unmarshal tool refs: %w", err)
	}
	return tools, nil
}
