package turns

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jiawei666/egent/application/runtime"
	"github.com/jiawei666/egent/application/sessions"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// StartTurn 创建并异步启动一个 Agent 轮次。
func (m *Turns) StartTurn(
	ctx context.Context,
	request StartTurnRequest,
) (*runtime.TurnHandle, error) {
	if ctx == nil {
		return nil, fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.SessionID) == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}
	// 待处理输入在投递时就已落库：每次接受前重新读取，重启或上次启动失败
	// 都不会丢掉它们。它们排在新输入之前，按消息标识去重。
	pendingInputs, err := m.loadPendingInputs(ctx, request.SessionID)
	if err != nil {
		return nil, err
	}
	if len(request.Input.Messages) == 0 && len(pendingInputs) == 0 {
		return nil, fmt.Errorf("runtime: at least one input message is required")
	}

	if request.ParentTurnID != "" {
		m.state.Mu.RLock()
		if _, ok := m.state.TurnHandles[request.ParentTurnID]; !ok {
			m.state.Mu.RUnlock()
			return nil, fmt.Errorf(
				"%w: parent turn %s",
				apperrors.ErrRuntimeTurnNotFound,
				request.ParentTurnID,
			)
		}
		m.state.Mu.RUnlock()
	}

	if err := m.session.RequireSession(ctx, request.SessionID); err != nil {
		return nil, err
	}
	agentType, err := m.session.SessionAgentType(request.SessionID)
	if err != nil {
		return nil, err
	}
	turnID := runtime.NextID("turn")
	trigger := request.Trigger
	if trigger == "" {
		trigger = agentturn.TurnTriggerInput
	}
	if m.turnAcceptor == nil && m.session.Persistent() {
		// 持久化模式下必须走接受事务：否则序号只增不写轮次记录，两表会漂移。
		return nil, fmt.Errorf("runtime: turn acceptance store is not configured")
	}
	var acceptance agentturn.TurnAcceptance
	if m.turnAcceptor != nil {
		// 接受是轮次成立的唯一时点：序号、轮次记录、输入、目标额度与请求凭据
		// 一次提交；待处理输入在同一事务里被消费。
		inputs := mergePendingInputs(pendingInputs, request.Input.Messages)
		pendingIDs := make([]string, 0, len(pendingInputs))
		for _, message := range pendingInputs {
			pendingIDs = append(pendingIDs, message.ID)
		}
		acceptance = agentturn.TurnAcceptance{
			SessionID:       request.SessionID,
			TurnID:          turnID,
			ParentTurnID:    request.ParentTurnID,
			AgentType:       agentType,
			Trigger:         trigger,
			Inputs:          sessions.NormalizeMessages(request.SessionID, turnID, 0, inputs),
			StartedAt:       time.Now(),
			Owner:           m.state.InstanceID,
			RequestID:       request.RequestID,
			PendingInputIDs: pendingIDs,
		}
		// 同键重试在占名额之前回放：原轮次可能仍在运行，名额正被它占着。
		if request.RequestID != "" {
			accepted, found, lookupErr := m.turnAcceptor.LookupTurnRequest(ctx, acceptance)
			if lookupErr != nil {
				return nil, fmt.Errorf("runtime: lookup turn request: %w", lookupErr)
			}
			if found {
				return m.replayTurn(ctx, accepted)
			}
		}
	}
	// 工具未就绪时在用例层就拒绝：此刻还没有分配序号、写消息、扣额度或
	// 调 Agent，不留下任何事实；界面上的提前拦截只是提示，正确性在这里。
	// 同键重试已经回放过的轮次排在前面，不受加载状态影响。
	if m.state.ToolsLoading() {
		slog.Warn(
			"turn start refused",
			"session_id", request.SessionID,
			"error", apperrors.ErrRuntimeToolsLoading,
		)
		return nil, fmt.Errorf("%w: %s", apperrors.ErrRuntimeToolsLoading, request.SessionID)
	}
	// 在接受事务前取得名额，确保同一会话只有一个轮次。
	if err := m.state.ReserveSessionTurn(request.SessionID); err != nil {
		slog.Warn(
			"turn start refused",
			"session_id", request.SessionID,
			"turn_id", turnID,
			"error", err,
		)
		return nil, err
	}
	reserved := true
	defer func() {
		if reserved {
			m.state.ReleaseSessionTurnReservation(request.SessionID)
		}
	}()

	// 加载期间注册表仍在写入，只有就绪后才能恢复会话工具或构造 Agent。
	sessionAgent, err := m.session.PrepareSessionAgent(request.SessionID, agentType)
	if err != nil {
		return nil, err
	}
	var turnSequence uint64
	var acceptedInputs, history []convmessage.Message
	if m.turnAcceptor != nil {
		accepted, acceptErr := m.turnAcceptor.AcceptTurn(ctx, acceptance)
		if acceptErr != nil {
			slog.Warn(
				"turn start refused",
				"session_id", request.SessionID,
				"turn_id", turnID,
				"error", acceptErr,
			)
			return nil, fmt.Errorf("runtime: accept turn: %w", acceptErr)
		}
		if accepted.Replayed {
			// 并发重试在事务内才发现原凭据：本次没有写入任何事实，名额随
			// 收尾释放，直接回放原轮次。
			return m.replayTurn(ctx, accepted)
		}
		turnSequence = accepted.TurnSequence
		acceptedInputs = accepted.Inputs
		history, err = m.session.MergeAcceptedInputs(ctx, request.SessionID, turnSequence, acceptedInputs)
		if err != nil {
			// 已经接受：保留轮次与输入，把这次启动失败写进轮次记录。
			m.failAcceptedTurn(turnID, err)
			return nil, err
		}
	} else {
		sequence, err := m.session.AllocateTurnSequence(ctx, request.SessionID)
		if err != nil {
			return nil, err
		}
		turnSequence = sequence
	}

	info := agentturn.TurnInfo{
		TurnID:       turnID,
		TurnSequence: turnSequence,
		ParentTurnID: request.ParentTurnID,
		SessionID:    request.SessionID,
		AgentType:    agentType,
	}
	slog.Info(
		"turn starting",
		"session_id", request.SessionID,
		"turn_id", turnID,
		"turn_sequence", turnSequence,
		"agent_type", agentType,
		"parent_turn_id", request.ParentTurnID,
	)
	// 清单只描述本轮要做什么：新一轮开始就先清空，模型自己重写。
	m.clearSessionTodos(ctx, request.SessionID)

	// 所有入口只传本轮新增输入，会话用例负责组装模型可见历史。
	input := request.Input
	input.TurnID = turnID
	input.SessionID = request.SessionID
	input.AgentType = agentType
	input.ParentTurnID = request.ParentTurnID
	input.TurnSequence = turnSequence
	input.WorkingDirectory = m.session.WorkingDirectory(request.SessionID)
	input.GoalTurn = request.Input.GoalTurn
	if m.turnAcceptor != nil {
		input.Messages = history
		input.NewMessages = acceptedInputs
	} else {
		messages, added, err := m.session.SessionMessagesWith(
			ctx,
			request.SessionID,
			turnID,
			turnSequence,
			input.Messages,
		)
		if err != nil {
			return nil, err
		}
		input.Messages = messages
		input.NewMessages = added
	}
	if len(input.Messages) == 0 {
		err := fmt.Errorf("runtime: at least one input message is required")
		m.failAcceptedTurn(turnID, err)
		return nil, err
	}
	input.ContextAnchor = m.session.ContextAnchor(ctx, request.SessionID)

	turn := agentturn.NewTurn(info, time.Now())
	input.Inbox = turn.Inbox()
	stream, err := sessionAgent.Turn(ctx, input)
	if err != nil {
		slog.Error(
			"turn start failed",
			"session_id", request.SessionID,
			"turn_id", turnID,
			"turn_sequence", turnSequence,
			"agent_type", agentType,
			"error", err,
		)
		m.failAcceptedTurn(turnID, err)
		return nil, fmt.Errorf("runtime: start turn: %w", err)
	}

	m.state.Mu.Lock()
	session := m.state.EnsureSession(request.SessionID)
	session.TurnCount = turnSequence
	handle := runtime.NewTurnHandle(
		turn,
		stream,
		m.handleTurnFinished,
		func(target agentturn.InboxTarget, messages []convmessage.Message) {
			if target == agentturn.InboxNextStep {
				m.session.AppendTurnMessages(
					request.SessionID,
					turnID,
					turnSequence,
					messages,
				)
			}
		},
	)
	m.state.TurnHandles[turnID] = handle
	if request.ParentTurnID != "" {
		if m.state.Children[request.ParentTurnID] == nil {
			m.state.Children[request.ParentTurnID] = make(map[string]struct{})
		}
		m.state.Children[request.ParentTurnID][turnID] = struct{}{}
	}
	m.state.Mu.Unlock()
	// 句柄已经登记，运行状态改由 turnHandles 反映。
	m.state.ReleaseSessionTurnReservation(request.SessionID)
	reserved = false
	slog.Info(
		"turn started",
		"session_id", request.SessionID,
		"turn_id", turnID,
		"turn_sequence", turnSequence,
		"agent_type", agentType,
		"parent_turn_id", request.ParentTurnID,
	)
	go m.events.DrainTurn(handle)
	return handle, nil
}

// turnFinishTimeout 限制轮次终态写入仓储的等待时间。
const turnFinishTimeout = 5 * time.Second

// failAcceptedTurn 把已接受但未能启动的轮次标记为失败。
//
// 输入与额度已经在接受事务里提交，这里只补终态，避免留下永远处于运行中的记录。
func (m *Turns) failAcceptedTurn(turnID string, cause error) {
	if m.turnAcceptor == nil || turnID == "" || cause == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnFinishTimeout)
	defer cancel()
	if err := m.turnRecords.Settle(ctx, turnID, agentturn.TurnFinish{
		Status:        agentturn.TurnStatusFailed,
		FailureReason: cause.Error(),
		At:            time.Now(),
	}); err != nil {
		slog.Warn("mark accepted turn failed", "turn_id", turnID, "error", err)
	}
}

// StartTurns 并发启动一组轮次；任一轮次启动失败时取消本批次已启动轮次。
func (m *Turns) StartTurns(
	ctx context.Context,
	requests []StartTurnRequest,
) ([]*runtime.TurnHandle, error) {
	if ctx == nil {
		return nil, fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	handles := make([]*runtime.TurnHandle, len(requests))
	errs := make([]error, len(requests))
	var waitGroup sync.WaitGroup
	for index, request := range requests {
		waitGroup.Add(1)
		go func(index int, request StartTurnRequest) {
			defer waitGroup.Done()
			handles[index], errs[index] = m.StartTurn(ctx, request)
		}(index, request)
	}
	waitGroup.Wait()

	for _, err := range errs {
		if err == nil {
			continue
		}
		for _, started := range handles {
			if started != nil {
				_ = m.CancelTurn(context.Background(), started.Info().TurnID)
			}
		}
		return nil, err
	}
	return handles, nil
}
