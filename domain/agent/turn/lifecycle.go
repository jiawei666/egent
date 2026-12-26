package turn

import (
	"context"
	"errors"
	"time"
)

// Turn 管理一次轮次的状态和结算。身份与开始时间固定，调用方负责同步状态读写。
type Turn struct {
	inbox   MessageInbox
	outcome TurnOutcome
	settled bool
}

// NewTurn 创建已开始执行的轮次。
func NewTurn(info TurnInfo, startedAt time.Time) *Turn {
	return &Turn{outcome: TurnOutcome{Info: info, StartedAt: startedAt, Status: TurnStatusRunning}}
}

// RestoreTurn 从记录恢复已结算的轮次。中断或缺少终态的记录按失败回放。
func RestoreTurn(record TurnRecord) *Turn {
	turn := NewTurn(TurnInfo{
		TurnID:       record.ID,
		TurnSequence: record.TurnSequence,
		ParentTurnID: record.ParentTurnID,
		SessionID:    record.SessionID,
		AgentType:    record.AgentType,
	}, record.StartedAt)
	turn.settled = true
	turn.outcome.FinishedAt = record.StartedAt
	if record.FinishedAt != nil {
		turn.outcome.FinishedAt = *record.FinishedAt
	}
	switch record.Status {
	case TurnStatusCompleted:
		turn.outcome.Status = TurnStatusCompleted
	case TurnStatusCanceled:
		turn.outcome.Status = TurnStatusCanceled
		turn.outcome.Err = context.Canceled
	default:
		turn.outcome.Status = TurnStatusFailed
		if record.FailureReason != "" {
			turn.outcome.Err = errors.New(record.FailureReason)
		}
	}
	return turn
}

// Info 返回轮次身份。
func (t *Turn) Info() TurnInfo { return t.outcome.Info }

// StartedAt 返回轮次开始时间。
func (t *Turn) StartedAt() time.Time { return t.outcome.StartedAt }

// Status 返回当前轮次状态。
func (t *Turn) Status() TurnStatus { return t.outcome.Status }

// IsTerminal 报告轮次是否已停止接收输入。
func (s TurnStatus) IsTerminal() bool {
	switch s {
	case TurnStatusCompleted, TurnStatusFailed, TurnStatusCanceled, TurnStatusInterrupted:
		return true
	default:
		return false
	}
}

// Cancel 在关闭事件流之前锁定取消状态，只有首次取消需要关流。
func (t *Turn) Cancel() bool {
	if t.Status() != TurnStatusRunning {
		return false
	}
	t.outcome.Status = TurnStatusCanceled
	return true
}

// Finish 只结算一次。显式取消优先于关流期间到达的结果或错误。
func (t *Turn) Finish(result *TurnResult, err error, at time.Time) bool {
	if t.settled {
		return false
	}
	t.settled = true
	t.outcome.FinishedAt = at
	switch {
	case t.Status() == TurnStatusCanceled:
		t.outcome.Err = context.Canceled
	case err != nil:
		t.outcome.Status = TurnStatusFailed
		t.outcome.Err = err
	case result == nil:
		t.outcome.Status = TurnStatusFailed
		t.outcome.Err = errors.New("agent: completed event has no result")
	default:
		t.outcome.Status = TurnStatusCompleted
		t.outcome.Result = result
	}
	return true
}

// Outcome 返回结算后的轮次结果。
func (t *Turn) Outcome() TurnOutcome { return t.outcome }
