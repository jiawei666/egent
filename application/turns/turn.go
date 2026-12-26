package turns

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jiawei666/egent/application/events"
	"github.com/jiawei666/egent/application/goals"
	"github.com/jiawei666/egent/application/runtime"
	"github.com/jiawei666/egent/application/sessions"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// Turns 接受与执行轮次，结算时安排后续输入或目标续行。
type Turns struct {
	// state 是与其他用例共享的运行时索引。
	state *runtime.State
	// session 管理本轮绑定与历史。
	session *sessions.Sessions
	// goals 判定并启动目标续行；装配时注入。
	goals *goals.Goals
	// events 消费本轮事件流并广播。
	events *events.Events
	// turnAcceptor 提交轮次接受事务；为空时退回仅内存模式。
	turnAcceptor TurnAcceptor
	// turnRecords 是轮次记录的领域方法，终态写入与记录读取都在这里。
	turnRecords *agentturn.Turns
	// todos 是轮次清单的领域方法；未接入仓储时不清空清单。
	todos *agentturn.Todos
	// pendingInputs 是待处理输入的领域方法；未接入仓储时下一轮输入只留在内存。
	pendingInputs *agentturn.PendingInputs
}

// New 构造轮次用例，共享内核状态并注入会话、事件与领域方法。
func New(
	state *runtime.State,
	session *sessions.Sessions,
	eventHub *events.Events,
	acceptor TurnAcceptor,
	turnRecords *agentturn.Turns,
	todos *agentturn.Todos,
	pendingInputs *agentturn.PendingInputs,
) *Turns {
	return &Turns{
		state:         state,
		session:       session,
		events:        eventHub,
		turnAcceptor:  acceptor,
		turnRecords:   turnRecords,
		todos:         todos,
		pendingInputs: pendingInputs,
	}
}

// SetGoals 注入目标用例；轮次结算时由它判定能否续行并安排下一轮。
func (m *Turns) SetGoals(goalCases *goals.Goals) {
	m.goals = goalCases
}

// replayTurn 返回同键重试对应的既有轮次，不启动任何新的执行。
//
// 句柄还在内存里（含已结算的近期轮次）就直接返回它；进程重启后按持久记录构造
// 只读句柄，终态与原因来自记录，重复投递会被当作不在运行而拒绝。
func (m *Turns) replayTurn(
	ctx context.Context,
	accepted agentturn.AcceptedTurn,
) (*runtime.TurnHandle, error) {
	m.state.Mu.RLock()
	handle, exists := m.state.TurnHandles[accepted.TurnID]
	m.state.Mu.RUnlock()
	if exists {
		return handle, nil
	}
	record, notFound, err := m.turnRecords.Load(ctx, accepted.TurnID)
	if err != nil {
		return nil, fmt.Errorf("runtime: read replayed turn: %w", err)
	}
	if notFound {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, accepted.TurnID)
	}
	return runtime.RecordedTurn(record), nil
}

// handleTurnFinished 在轮次成功后更新缓存，并把遗留输入升级为后续轮次。
func (m *Turns) handleTurnFinished(handle *runtime.TurnHandle, outcome agentturn.TurnOutcome) {
	m.finishTurnRecord(outcome)
	if outcome.Status != agentturn.TurnStatusCompleted {
		return
	}
	if outcome.Result != nil {
		m.saveContextAnchor(outcome.Info.SessionID, outcome.Result.ContextAnchor)
		m.session.RecordTurnResult(
			outcome.Info.SessionID,
			outcome.Info.TurnID,
			outcome.Info.TurnSequence,
			outcome.Result.Message,
		)
	}
	persisted, err := m.loadPendingInputs(context.Background(), outcome.Info.SessionID)
	if err != nil {
		persisted = nil
		slog.Warn(
			"read pending inputs failed",
			"session_id", handle.Info().SessionID,
			"error", err,
		)
	}
	action, pending := handle.PlanFinish(persisted, m.goals.Resumable(outcome.Info.SessionID))
	switch action {
	case agentturn.FinishFollowUp:
		if err := m.startFollowupWithMessages(handle, pending); err != nil {
			// 输入已落库：启动失败不丢，下一次接受会带上它们。
			slog.Warn(
				"follow-up turn not started; inputs stay pending",
				"session_id", handle.Info().SessionID,
				"turn_id", handle.Info().TurnID,
				"error", err,
			)
		}
	case agentturn.FinishGoal:
		m.goals.StartNextTurn(handle)
	}
}

// TurnRecord 按标识读取轮次记录。
func (m *Turns) TurnRecord(
	ctx context.Context,
	turnID string,
) (agentturn.TurnRecord, bool, error) {
	return m.turnRecords.Load(ctx, turnID)
}

// TurnRecords 按序号返回会话的轮次记录。
func (m *Turns) TurnRecords(
	ctx context.Context,
	sessionID string,
) ([]agentturn.TurnRecord, error) {
	return m.turnRecords.List(ctx, sessionID)
}

// finishTurnRecord 把轮次终态写进轮次记录。
//
// 记录写在接受事务里已经存在，这里只补终态；重复结算或写失败都只告警，不影响
// 已经对客户端生效的轮次结果。
func (m *Turns) finishTurnRecord(outcome agentturn.TurnOutcome) {
	if m.turnAcceptor == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnFinishTimeout)
	defer cancel()
	// 成功轮次把最终消息、累计用量与模型写进记录：终态能脱离事件流读取。
	if err := m.turnRecords.Settle(ctx, outcome.Info.TurnID, agentturn.FinishOutcome(outcome)); err != nil {
		slog.Warn(
			"finish turn record failed",
			"session_id", outcome.Info.SessionID,
			"turn_id", outcome.Info.TurnID,
			"error", err,
		)
	}
}

// saveContextAnchor 保存本轮最后一条真实请求的用量锚。
//
// 锚只在轮次终态写一次，不跟进每一步：轮次内用内存锚，跨进程才需要持久化。
func (m *Turns) saveContextAnchor(sessionID string, anchor *modelcontext.ContextAnchor) {
	if anchor == nil || !m.session.Persistent() {
		return
	}
	if sessionID == "" {
		return
	}
	if err := m.session.SaveContextAnchor(context.Background(), sessionID, *anchor); err != nil {
		slog.Warn(
			"save context anchor",
			"session_id", sessionID,
			"error", err,
		)
	}
}

// loadPendingInputs 按投递顺序读取会话的待处理输入；未接仓储时为空。
func (m *Turns) loadPendingInputs(
	ctx context.Context,
	sessionID string,
) ([]convmessage.Message, error) {
	if !m.pendingInputs.Persistent() {
		return nil, nil
	}
	messages, err := m.pendingInputs.List(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: read pending inputs: %w", err)
	}
	return messages, nil
}

// mergePendingInputs 把待处理输入排在新输入之前，并按消息标识去重。
//
// 后续轮次会把刚读到的待处理输入原样再传一次：去重保证同一份输入只写一次，
// 同时保留“先遗留、后新输入”的顺序。
func mergePendingInputs(pending, inputs []convmessage.Message) []convmessage.Message {
	if len(pending) == 0 {
		return inputs
	}
	seen := make(map[string]struct{}, len(inputs))
	for _, message := range inputs {
		if message.ID != "" {
			seen[message.ID] = struct{}{}
		}
	}
	merged := make([]convmessage.Message, 0, len(pending)+len(inputs))
	for _, message := range pending {
		if message.ID != "" {
			if _, ok := seen[message.ID]; ok {
				continue
			}
			seen[message.ID] = struct{}{}
		}
		merged = append(merged, message)
	}
	return append(merged, inputs...)
}

// startFollowupWithMessages 使用已经记录的输入消息启动同一 Agent 的后续轮次。
func (m *Turns) startFollowupWithMessages(
	handle *runtime.TurnHandle,
	messages []convmessage.Message,
) error {
	info := handle.Info()
	_, err := m.StartTurn(
		context.Background(),
		StartTurnRequest{
			SessionID:    info.SessionID,
			ParentTurnID: info.ParentTurnID,
			Input: agentturn.TurnInput{
				Messages: messages,
			},
		},
	)
	return err
}

// CancelTurn 取消运行中的轮次。
func (m *Turns) CancelTurn(ctx context.Context, turnID string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if strings.TrimSpace(turnID) == "" {
		return fmt.Errorf("runtime: turn id is required")
	}

	m.state.Mu.RLock()
	handle, exists := m.state.TurnHandles[turnID]
	m.state.Mu.RUnlock()
	if !exists {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, turnID)
	}
	return handle.Cancel()
}

// TurnCount 返回会话已经分配的轮次数量。
func (m *Turns) TurnCount(ctx context.Context, sessionID string) (uint64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if strings.TrimSpace(sessionID) == "" {
		return 0, fmt.Errorf("runtime: session id is required")
	}
	return m.session.TurnCount(ctx, sessionID)
}
