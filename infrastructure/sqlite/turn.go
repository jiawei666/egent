package sqlite

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TurnStore 负责轮次记录的接受事务。
//
// 接受是轮次成立的唯一时点：会话内序号、轮次记录、尚未记录的初始输入和目标
// 续行额度在同一个短事务里提交，任一步失败整体回滚，提交之后才允许启动执行。
type TurnStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewTurnStore 创建轮次仓储。
func NewTurnStore(db *gorm.DB, location *time.Location) *TurnStore {
	return &TurnStore{db: db, location: location}
}

// turnRecord 是 turns 表的行映射。
type turnRecord struct {
	// ID 是轮次主键。
	ID string `gorm:"column:id;primaryKey;type:text"`
	// SessionID 是轮次所属会话。
	SessionID string `gorm:"column:session_id;not null"`
	// TurnSequence 是会话内轮次序号。
	TurnSequence uint64 `gorm:"column:turn_sequence;not null"`
	// ParentTurnID 是委派或续行的父轮次。
	ParentTurnID string `gorm:"column:parent_turn_id;not null;default:''"`
	// AgentType 是执行本轮次的 Agent 类型。
	AgentType string `gorm:"column:agent_type;not null;default:''"`
	// Trigger 是触发原因。
	Trigger string `gorm:"column:trigger;not null;default:'input'"`
	// Status 是轮次状态。
	Status string `gorm:"column:status;not null;default:'running'"`
	// GoalTurn 是目标续行序号；普通轮次为 0。
	GoalTurn int `gorm:"column:goal_turn;not null;default:0"`
	// FailureReason 是失败原因。
	FailureReason string `gorm:"column:failure_reason;not null;default:''"`
	// FinalMessageID 是成功轮次的最终助手消息标识。
	FinalMessageID string `gorm:"column:final_message_id;not null;default:''"`
	// InputTokens 是本轮累计输入 token 数。
	InputTokens int `gorm:"column:input_tokens;not null;default:0"`
	// OutputTokens 是本轮累计输出 token 数。
	OutputTokens int `gorm:"column:output_tokens;not null;default:0"`
	// TotalTokens 是本轮累计 token 总数。
	TotalTokens int `gorm:"column:total_tokens;not null;default:0"`
	// Model 是本次轮次使用的主模型标识。
	Model string `gorm:"column:model;not null;default:''"`
	// Owner 是接受轮次的进程实例标识。
	Owner string `gorm:"column:owner;not null;default:''"`
	// StartedAt 是接受时间。
	StartedAt time.Time `gorm:"column:started_at;not null"`
	// FinishedAt 是终态时间；运行中为空。
	FinishedAt *time.Time `gorm:"column:finished_at"`
}

// TableName 返回轮次记录对应的数据库表名。
func (turnRecord) TableName() string {
	return "turns"
}

// turnRequestRecord 是 turn_requests 表的行映射：一次接受的去重凭据。
//
// 键是会话内唯一的请求凭据，值是接受时的请求指纹与原轮次：同键同参重试返回
// 原轮次，同键异参拒绝。凭据与轮次在同一接受事务里写入，拒绝时不留下记录。
type turnRequestRecord struct {
	// SessionID 是接受轮次的会话。
	SessionID string `gorm:"column:session_id;primaryKey;type:text"`
	// RequestID 是客户端为同一意图生成的重试凭据。
	RequestID string `gorm:"column:request_id;primaryKey;type:text"`
	// Fingerprint 是规范化后的请求内容指纹。
	Fingerprint string `gorm:"column:fingerprint;not null"`
	// TurnID 是这次请求接受的轮次。
	TurnID string `gorm:"column:turn_id;not null;index"`
	// CreatedAt 是接受时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName 返回接受凭据对应的数据库表名。
func (turnRequestRecord) TableName() string {
	return "turn_requests"
}

// AcceptTurn 在一个短事务里提交轮次接受的完整写入。
func (s *TurnStore) AcceptTurn(
	ctx context.Context,
	request agentturn.TurnAcceptance,
) (agentturn.AcceptedTurn, error) {
	if err := request.Validate(); err != nil {
		return agentturn.AcceptedTurn{}, err
	}
	if request.StartedAt.IsZero() {
		request.StartedAt = time.Now()
	}
	var accepted agentturn.AcceptedTurn
	err := withBusyRetry(ctx, func() error {
		accepted = agentturn.AcceptedTurn{}
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return s.accept(tx, request, &accepted)
		})
	})
	if err != nil {
		return agentturn.AcceptedTurn{}, err
	}
	return accepted, nil
}

// accept 在已开启的写事务里完成校验与写入。
func (s *TurnStore) accept(
	tx *gorm.DB,
	request agentturn.TurnAcceptance,
	accepted *agentturn.AcceptedTurn,
) error {
	// 同键重试在读路径直接回放：已接受的轮次可能仍在运行，不能再分配序号。
	fingerprint := ""
	if request.RequestID != "" {
		computed, err := request.RequestFingerprint()
		if err != nil {
			return err
		}
		fingerprint = computed
		existing, found, err := lookupTurnRequest(tx, request.SessionID, request.RequestID)
		if err != nil {
			return err
		}
		if found {
			return s.replayAcceptedTurn(tx, existing, fingerprint, accepted)
		}
	}

	session, err := s.openSession(tx, request.SessionID)
	if err != nil {
		return err
	}

	// 目标轮次先在事务内复核资格并扣一次额度；失败时整组回滚。
	if request.Trigger == agentturn.TurnTriggerGoal {
		turnsStarted, err := s.reserveGoalTurn(tx, request.SessionID, request.StartedAt)
		if err != nil {
			return err
		}
		accepted.GoalTurnsStarted = turnsStarted
	}

	sequence, err := s.nextTurnSequence(tx, request.SessionID, session.TurnCount, request.StartedAt)
	if err != nil {
		return err
	}
	accepted.TurnSequence = sequence

	record := turnRecord{
		ID:           request.TurnID,
		SessionID:    request.SessionID,
		TurnSequence: sequence,
		ParentTurnID: request.ParentTurnID,
		AgentType:    string(request.AgentType),
		Trigger:      string(request.Trigger),
		Status:       string(agentturn.TurnStatusRunning),
		GoalTurn:     accepted.GoalTurnsStarted,
		Owner:        request.Owner,
		StartedAt:    inLocation(request.StartedAt, s.location),
	}
	if err := tx.Create(&record).Error; err != nil {
		return fmt.Errorf("accept turn: %w", err)
	}

	inputs := make([]convmessage.Message, 0, len(request.Inputs))
	for _, message := range request.Inputs {
		message.SessionID = request.SessionID
		message.TurnID = request.TurnID
		message.TurnSequence = sequence
		inputs = append(inputs, message)
	}
	// 已在日志里的输入不重复追加：判断依据是消息标识，不按正文去重。
	pending, err := agentturn.UnrecordedInputs(inputs, func(id string) (bool, error) {
		var count int64
		if err := tx.Model(&messageRecord{}).Where("id = ?", id).Count(&count).Error; err != nil {
			return false, fmt.Errorf("check recorded input: %w", err)
		}
		return count > 0, nil
	})
	if err != nil {
		return err
	}
	assigned, err := insertMessages(tx, s.location, pending)
	if err != nil {
		return fmt.Errorf("accept turn inputs: %w", err)
	}
	accepted.Inputs = assigned
	// 待处理输入随这次接受一起消费：同一事务删除，提交失败整体回滚。
	if len(request.PendingInputIDs) > 0 {
		if err := tx.Where("session_id = ? AND id IN ?", request.SessionID, request.PendingInputIDs).
			Delete(&pendingInputRecord{}).Error; err != nil {
			return fmt.Errorf("consume pending inputs: %w", err)
		}
	}
	accepted.TurnID = request.TurnID
	if request.RequestID != "" {
		credential := turnRequestRecord{
			SessionID:   request.SessionID,
			RequestID:   request.RequestID,
			Fingerprint: fingerprint,
			TurnID:      request.TurnID,
			CreatedAt:   inLocation(request.StartedAt, s.location),
		}
		if err := tx.Create(&credential).Error; err != nil {
			return fmt.Errorf("record turn request: %w", err)
		}
	}
	return nil
}

// lookupTurnRequest 读取会话内的请求凭据；没有时 found 为假。
func lookupTurnRequest(
	tx *gorm.DB,
	sessionID string,
	requestID string,
) (turnRequestRecord, bool, error) {
	var rows []turnRequestRecord
	if err := tx.Where("session_id = ? AND request_id = ?", sessionID, requestID).
		Limit(1).
		Find(&rows).Error; err != nil {
		return turnRequestRecord{}, false, fmt.Errorf("read turn request: %w", err)
	}
	if len(rows) == 0 {
		return turnRequestRecord{}, false, nil
	}
	return rows[0], true, nil
}

// replayAcceptedTurn 在同键同参时回填原轮次的接受事实；异参返回冲突。
func (s *TurnStore) replayAcceptedTurn(
	tx *gorm.DB,
	existing turnRequestRecord,
	fingerprint string,
	accepted *agentturn.AcceptedTurn,
) error {
	if existing.Fingerprint != fingerprint {
		return fmt.Errorf(
			"%w: request %s was accepted with different content",
			apperrors.ErrStorageRequestConflict,
			existing.RequestID,
		)
	}
	var rows []turnRecord
	if err := tx.Where("id = ?", existing.TurnID).Limit(1).Find(&rows).Error; err != nil {
		return fmt.Errorf("read replayed turn: %w", err)
	}
	if len(rows) == 0 {
		return fmt.Errorf("%w: turn %s", apperrors.ErrStorageNotFound, existing.TurnID)
	}
	inputs, err := turnInputs(tx, s.location, existing.TurnID)
	if err != nil {
		return err
	}
	*accepted = agentturn.AcceptedTurn{
		TurnID:           rows[0].ID,
		TurnSequence:     rows[0].TurnSequence,
		Inputs:           inputs,
		GoalTurnsStarted: rows[0].GoalTurn,
		Replayed:         true,
	}
	return nil
}

// LookupTurnRequest 返回同键请求已经接受的轮次；没有记录时 found 为假。
//
// 运行时在接受前先用它回放重试：已接受的轮次可能仍在运行，此时会话名额被它
// 占用，直接走接受路径会先撞上“会话忙”，拿不到原凭据。
func (s *TurnStore) LookupTurnRequest(
	ctx context.Context,
	request agentturn.TurnAcceptance,
) (agentturn.AcceptedTurn, bool, error) {
	if request.RequestID == "" {
		return agentturn.AcceptedTurn{}, false, nil
	}
	fingerprint, err := request.RequestFingerprint()
	if err != nil {
		return agentturn.AcceptedTurn{}, false, err
	}
	existing, found, err := lookupTurnRequest(s.db.WithContext(ctx), request.SessionID, request.RequestID)
	if err != nil || !found {
		return agentturn.AcceptedTurn{}, false, err
	}
	var accepted agentturn.AcceptedTurn
	if err := s.replayAcceptedTurn(s.db.WithContext(ctx), existing, fingerprint, &accepted); err != nil {
		return agentturn.AcceptedTurn{}, false, err
	}
	return accepted, true, nil
}

// turnInputs 读取某个轮次接受时写入的初始输入（步骤 0 的消息）。
func turnInputs(
	tx *gorm.DB,
	location *time.Location,
	turnID string,
) ([]convmessage.Message, error) {
	var rows []messageRecord
	if err := tx.Where("turn_id = ? AND step_seq = 0", turnID).
		Order("sequence ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read turn inputs: %w", err)
	}
	return domainMessages(rows, location)
}

// openSession 读取会话并确认它还能接受新轮次。
func (s *TurnStore) openSession(
	tx *gorm.DB,
	sessionID string,
) (sessionRecord, error) {
	var rows []sessionRecord
	if err := tx.Select("id", "closed_at", "turn_count").
		Where("id = ?", sessionID).
		Limit(1).
		Find(&rows).Error; err != nil {
		return sessionRecord{}, fmt.Errorf("read session for acceptance: %w", err)
	}
	if len(rows) == 0 {
		return sessionRecord{}, fmt.Errorf("%w: session %s", apperrors.ErrStorageNotFound, sessionID)
	}
	row := rows[0]
	closedAt := time.Time{}
	if row.ClosedAt != nil {
		closedAt = *row.ClosedAt
	}
	if !(agentsession.Session{ID: sessionID, ClosedAt: closedAt}).IsOpen() {
		return sessionRecord{}, fmt.Errorf(
			"%w: session %s",
			apperrors.ErrRuntimeSessionClosed,
			sessionID,
		)
	}
	return row, nil
}

// reserveGoalTurn 复核目标资格并扣减一次续行额度。
func (s *TurnStore) reserveGoalTurn(
	tx *gorm.DB,
	sessionID string,
	at time.Time,
) (int, error) {
	var goals []goalRecord
	if err := tx.Where("session_id = ?", sessionID).Limit(1).Find(&goals).Error; err != nil {
		return 0, fmt.Errorf("read goal for acceptance: %w", err)
	}
	var current *agentsession.Goal
	if len(goals) != 0 {
		goal, err := domainGoal(goals[0], s.location)
		if err != nil {
			return 0, err
		}
		current = &goal
	}
	next, err := (agentsession.Session{ID: sessionID, Goal: current}).AcceptGoalTurn()
	if err != nil {
		return 0, err
	}
	updated := tx.Model(&goalRecord{}).
		Where("session_id = ? AND revision = ?", sessionID, current.Revision).
		Updates(map[string]any{
			"turns_started": next.TurnsStarted,
			"revision":      next.Revision,
			"updated_at":    inLocation(at, s.location),
		})
	if updated.Error != nil {
		return 0, fmt.Errorf("reserve goal turn: %w", updated.Error)
	}
	if updated.RowsAffected == 0 {
		// 读到的版本已被并发改动：拒绝这次接受，调用方重新读取后重试。
		return 0, fmt.Errorf("%w: goal %s", apperrors.ErrStorageGoalStale, sessionID)
	}
	return next.TurnsStarted, nil
}

// nextTurnSequence 分配会话内的下一个轮次序号。
func (s *TurnStore) nextTurnSequence(
	tx *gorm.DB,
	sessionID string,
	known uint64,
	at time.Time,
) (uint64, error) {
	updated := tx.Model(&sessionRecord{}).
		Where("id = ? AND closed_at IS NULL", sessionID).
		Updates(map[string]any{
			"turn_count": gorm.Expr("turn_count + 1"),
			"updated_at": inLocation(at, s.location),
		})
	if updated.Error != nil {
		return 0, fmt.Errorf("next turn sequence: %w", updated.Error)
	}
	if updated.RowsAffected == 0 {
		// 事务内刚读到会话，这里落空只可能是并发关闭。
		return 0, fmt.Errorf("%w: session %s", apperrors.ErrRuntimeSessionClosed, sessionID)
	}
	return known + 1, nil
}

// FinishTurn 写入轮次终态；只对仍在运行的轮次生效，重复调用保持首次结果。
func (s *TurnStore) FinishTurn(
	ctx context.Context,
	turnID string,
	finish agentturn.TurnFinish,
) error {
	if turnID == "" {
		return fmt.Errorf("finish turn: id is required")
	}
	switch finish.Status {
	case agentturn.TurnStatusCompleted, agentturn.TurnStatusFailed, agentturn.TurnStatusCanceled, agentturn.TurnStatusInterrupted:
	case agentturn.TurnStatusRunning:
		return fmt.Errorf("finish turn: %q is not a terminal status", finish.Status)
	default:
		return fmt.Errorf("finish turn: unknown status %q", finish.Status)
	}
	result := s.db.WithContext(ctx).
		Model(&turnRecord{}).
		Where("id = ? AND status = ?", turnID, string(agentturn.TurnStatusRunning)).
		Updates(map[string]any{
			"status":           string(finish.Status),
			"failure_reason":   finish.FailureReason,
			"final_message_id": finish.FinalMessageID,
			"input_tokens":     finish.Usage.InputTokens,
			"output_tokens":    finish.Usage.OutputTokens,
			"total_tokens":     finish.Usage.TotalTokens,
			"model":            finish.Model,
			"finished_at":      inLocation(finish.At, s.location),
		})
	if result.Error != nil {
		return fmt.Errorf("finish turn: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		// 轮次已由中断识别或另一次结算写过终态：保留首次结果，不当失败处理。
		return nil
	}
	return nil
}

// ListTurns 按会话返回轮次记录，按序号升序，供重载与中断识别使用。
// GetTurn 按标识读取单条轮次记录。
func (s *TurnStore) GetTurn(
	ctx context.Context,
	turnID string,
) (agentturn.TurnRecord, bool, error) {
	if turnID == "" {
		return agentturn.TurnRecord{}, false, fmt.Errorf("get turn: turn id is required")
	}
	var rows []turnRecord
	if err := s.db.WithContext(ctx).Where("id = ?", turnID).Limit(1).Find(&rows).Error; err != nil {
		return agentturn.TurnRecord{}, false, fmt.Errorf("get turn: %w", err)
	}
	if len(rows) == 0 {
		return agentturn.TurnRecord{}, true, nil
	}
	return s.domainTurn(rows[0]), false, nil
}

// ListTurns 按序号返回会话的轮次记录。
func (s *TurnStore) ListTurns(ctx context.Context, sessionID string) ([]agentturn.TurnRecord, error) {
	var rows []turnRecord
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("turn_sequence ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list turns: %w", err)
	}
	records := make([]agentturn.TurnRecord, 0, len(rows))
	for _, row := range rows {
		records = append(records, s.domainTurn(row))
	}
	return records, nil
}

// domainTurn 把行映射为领域记录。
func (s *TurnStore) domainTurn(row turnRecord) agentturn.TurnRecord {
	record := agentturn.TurnRecord{
		ID:             row.ID,
		SessionID:      row.SessionID,
		TurnSequence:   row.TurnSequence,
		ParentTurnID:   row.ParentTurnID,
		AgentType:      agentsession.AgentType(row.AgentType),
		Trigger:        agentturn.TurnTrigger(row.Trigger),
		Status:         agentturn.TurnStatus(row.Status),
		GoalTurn:       row.GoalTurn,
		Owner:          row.Owner,
		FailureReason:  row.FailureReason,
		FinalMessageID: row.FinalMessageID,
		Usage: modelcontext.LLMUsage{
			InputTokens:  row.InputTokens,
			OutputTokens: row.OutputTokens,
			TotalTokens:  row.TotalTokens,
		},
		Model:     row.Model,
		StartedAt: inLocation(row.StartedAt, s.location),
	}
	if row.FinishedAt != nil {
		finished := inLocation(*row.FinishedAt, s.location)
		record.FinishedAt = &finished
	}
	return record
}

// RecoverInterruptedTurns 在启动时将所有遗留的运行中轮次标记为中断。
// 调用方必须已取得单实例锁，且尚未接受新轮次。
func (s *TurnStore) RecoverInterruptedTurns(ctx context.Context, at time.Time) (int, error) {
	result := s.db.WithContext(ctx).Model(&turnRecord{}).
		Where("status = ?", string(agentturn.TurnStatusRunning)).
		Updates(map[string]any{
			"status":         string(agentturn.TurnStatusInterrupted),
			"failure_reason": "the process that accepted this turn is gone",
			"finished_at":    inLocation(at, s.location),
		})
	if result.Error != nil {
		return 0, fmt.Errorf("recover interrupted turns: %w", result.Error)
	}
	return int(result.RowsAffected), nil
}
