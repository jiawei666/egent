package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jiawei666/egent/core/agent"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TurnStatus 表示 Runtime 轮次的生命周期状态。
type TurnStatus string

const (
	// TurnQueued 表示轮次已排队但尚未运行。
	TurnQueued TurnStatus = "queued"
	// TurnRunning 表示轮次正在运行。
	TurnRunning TurnStatus = "running"
	// TurnCompleted 表示轮次成功完成。
	TurnCompleted TurnStatus = "completed"
	// TurnFailed 表示轮次因错误失败。
	TurnFailed TurnStatus = "failed"
	// TurnCanceled 表示轮次被取消。
	TurnCanceled TurnStatus = "canceled"
)

// TurnInfo 是 Runtime 持有的一次轮次身份及父级元数据。
type TurnInfo struct {
	// TurnID 是轮次的唯一标识。
	TurnID string
	// TurnSequence 是轮次在会话内单调递增的序号。
	TurnSequence uint64
	// ParentTurnID 是父轮次标识，没有父轮次时为空。
	ParentTurnID string
	// SessionID 是轮次所属会话标识。
	SessionID string
	// AgentType 是执行该轮次的 Agent 类型。
	AgentType domain.AgentType
}

// StartTurnRequest 请求 Runtime 执行一个 Agent 轮次。
type StartTurnRequest struct {
	// SessionID 是轮次所属会话标识。
	SessionID string
	// Input 中的 Messages 只包含本轮新增输入；Runtime 会在调用 Agent 前把
	// 它与会话历史合并。
	Input domain.TurnInput
	// ParentTurnID 关联父轮次；子轮次可以使用独立 SessionID。
	ParentTurnID string
}

// TurnOutcome 是 Runtime 轮次的终态结果。
type TurnOutcome struct {
	// Info 是轮次身份信息。
	Info TurnInfo
	// Status 是轮次终态。
	Status TurnStatus
	// Result 是成功轮次的输出。
	Result *domain.TurnResult
	// Err 是失败或取消原因。
	Err error
	// StartedAt 是轮次开始时间。
	StartedAt time.Time
	// FinishedAt 是轮次结束时间。
	FinishedAt time.Time
}

// TurnHandle 持有一个运行中轮次的状态，并向调用方提供状态和等待接口。
type TurnHandle struct {
	// info 是不可变的轮次身份信息。
	info TurnInfo
	// stream 是只由 Runtime 消费的 Agent 事件流。
	stream *agent.EventStream
	// inbox 接收轮次执行期间注入的下一步或下一轮消息。
	inbox *domain.MessageInbox
	// startedAt 是轮次句柄创建时间。
	startedAt time.Time
	// onFinish 在轮次结算时执行 Runtime 的收尾逻辑。
	onFinish func(*TurnHandle, TurnOutcome)
	// onEnqueue 在输入进入收件箱时同步更新 Runtime 缓存。
	onEnqueue func(domain.InboxTarget, []domain.Message)

	// mu 保护状态、结算标记、终态和等待错误。
	mu sync.RWMutex
	// status 是当前轮次状态。
	status TurnStatus
	// settled 表示终态已经结算，防止重复结算。
	settled bool

	// done 在轮次结算后关闭。
	done chan struct{}
	// drained 在 Runtime 消费完事件流后关闭。
	//
	// 结算比事件流结束更早：取消轮次时句柄立即结算，而 Agent 协程还在把
	// 已经产生的消息写完。退出时先取消再等这个信号，才能保证关闭数据库时
	// 没有正在写库的协程。
	drained chan struct{}
	// outcome 是成功或失败终态。
	outcome TurnOutcome
	// waitErr 是等待接口需要返回的失败原因。
	waitErr error
}

// newTurnHandle 创建一个处于运行状态的轮次句柄。
func newTurnHandle(
	info TurnInfo,
	stream *agent.EventStream,
	inbox *domain.MessageInbox,
	onFinish func(*TurnHandle, TurnOutcome),
	onEnqueue func(domain.InboxTarget, []domain.Message),
) *TurnHandle {
	handle := &TurnHandle{
		info:      info,
		stream:    stream,
		inbox:     inbox,
		startedAt: time.Now(),
		onFinish:  onFinish,
		onEnqueue: onEnqueue,
		status:    TurnRunning,
		done:      make(chan struct{}),
		drained:   make(chan struct{}),
	}
	return handle
}

// Info 返回轮次身份信息。
func (h *TurnHandle) Info() TurnInfo {
	return h.info
}

// Status 返回轮次当前状态。
func (h *TurnHandle) Status() TurnStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.status
}

// Wait 等待轮次结算，或在上下文取消时提前返回。
func (h *TurnHandle) Wait(ctx context.Context) (TurnOutcome, error) {
	if ctx == nil {
		return TurnOutcome{}, fmt.Errorf("runtime: context is nil")
	}

	select {
	case <-ctx.Done():
		return TurnOutcome{}, ctx.Err()
	case <-h.done:
		h.mu.RLock()
		defer h.mu.RUnlock()
		return h.outcome, h.waitErr
	}
}

// finish 原子地结算轮次终态、执行收尾回调并唤醒等待者。
func (h *TurnHandle) finish(result *domain.TurnResult, err error) {
	finishedAt := time.Now()
	h.mu.Lock()
	if h.settled {
		h.mu.Unlock()
		return
	}
	h.settled = true
	outcome := TurnOutcome{
		Info:       h.info,
		StartedAt:  h.startedAt,
		FinishedAt: finishedAt,
	}
	if h.status == TurnCanceled {
		outcome.Status = TurnCanceled
		outcome.Err = context.Canceled
		h.waitErr = context.Canceled
	} else if err != nil {
		h.status = TurnFailed
		outcome.Status = h.status
		outcome.Err = err
		h.waitErr = err
	} else {
		h.status = TurnCompleted
		outcome.Status = h.status
		outcome.Result = result
	}
	h.outcome = outcome
	onFinish := h.onFinish
	h.mu.Unlock()

	duration := finishedAt.Sub(h.startedAt)
	switch outcome.Status {
	case TurnCompleted:
		slog.Info(
			"turn completed",
			"session_id", h.info.SessionID,
			"turn_id", h.info.TurnID,
			"turn_sequence", h.info.TurnSequence,
			"agent_type", h.info.AgentType,
			"duration", duration,
		)
	case TurnCanceled:
		slog.Info(
			"turn canceled",
			"session_id", h.info.SessionID,
			"turn_id", h.info.TurnID,
			"turn_sequence", h.info.TurnSequence,
			"agent_type", h.info.AgentType,
			"duration", duration,
		)
	default:
		slog.Error(
			"turn failed",
			"session_id", h.info.SessionID,
			"turn_id", h.info.TurnID,
			"turn_sequence", h.info.TurnSequence,
			"agent_type", h.info.AgentType,
			"duration", duration,
			"error", err,
		)
	}

	if onFinish != nil {
		onFinish(h, outcome)
	}
	close(h.done)
}

// handleTurnFinished 在轮次成功后更新缓存，并把遗留输入升级为后续轮次。
func (m *Manager) handleTurnFinished(handle *TurnHandle, outcome TurnOutcome) {
	if outcome.Status != TurnCompleted {
		return
	}
	if outcome.Result != nil {
		m.saveContextAnchor(outcome.Info.SessionID, outcome.Result.ContextAnchor)
		m.recordTurnResult(
			outcome.Info.SessionID,
			outcome.Info.TurnID,
			outcome.Info.TurnSequence,
			outcome.Result.Message,
		)
	}
	if handle.inbox == nil {
		return
	}
	nextStep := handle.inbox.DrainNextStep()
	nextTurn := handle.inbox.DrainNextTurn()
	pending := append(nextStep, nextTurn...)
	if len(pending) == 0 {
		// 人类没有插话时才轮到目标续行：自动工作永远给人类输入让路。
		m.startNextGoalTurn(handle)
		return
	}
	_ = m.startFollowupWithMessages(handle, pending)
}

// saveContextAnchor 保存本轮最后一条真实请求的用量锚。
//
// 锚只在轮次终态写一次，不跟进每一步：轮次内用内存锚，跨进程才需要持久化。
func (m *Manager) saveContextAnchor(sessionID string, anchor *domain.ContextAnchor) {
	if anchor == nil || m.sessionRepo == nil {
		return
	}
	if sessionID == "" {
		return
	}
	if err := m.sessionRepo.SaveContextAnchor(context.Background(), sessionID, *anchor); err != nil {
		slog.Warn(
			"save context anchor",
			"session_id", sessionID,
			"error", err,
		)
	}
}

// startFollowupWithMessages 使用已经记录的输入消息启动同一 Agent 的后续轮次。
func (m *Manager) startFollowupWithMessages(
	handle *TurnHandle,
	messages []domain.Message,
) error {
	info := handle.Info()
	_, err := m.startTurn(
		context.Background(),
		StartTurnRequest{
			SessionID:    info.SessionID,
			ParentTurnID: info.ParentTurnID,
			Input: domain.TurnInput{
				Messages: messages,
			},
		},
		true,
	)
	return err
}

// cancel 把未结束轮次标记为取消并关闭底层事件流。
func (h *TurnHandle) cancel() error {
	h.mu.Lock()
	if isTerminalTurnStatus(h.status) {
		h.mu.Unlock()
		return nil
	}
	h.status = TurnCanceled
	h.mu.Unlock()

	if h.stream != nil {
		_ = h.stream.Close()
	}
	h.finish(nil, context.Canceled)
	return nil
}

// enqueue 把输入加入该轮次由 Runtime 持有的收件箱。
func (h *TurnHandle) enqueue(target domain.InboxTarget, messages ...domain.Message) error {
	if len(messages) == 0 {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if isTerminalTurnStatus(h.status) {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotRunning, h.info.TurnID)
	}
	if h.inbox == nil {
		return fmt.Errorf("runtime: turn %s has no inbox", h.info.TurnID)
	}
	h.inbox.Push(target, messages...)
	if h.onEnqueue != nil {
		h.onEnqueue(target, cloneRuntimeMessages(messages))
	}
	return nil
}

// isTerminalTurnStatus 报告状态是否已经进入不可再执行的终态。
func isTerminalTurnStatus(status TurnStatus) bool {
	switch status {
	case TurnCompleted, TurnFailed, TurnCanceled:
		return true
	default:
		return false
	}
}

// newTurnID 生成新的轮次标识。
func newTurnID() string {
	return nextRuntimeID("turn")
}

// nextRuntimeID 生成带前缀的随机标识，失败时回退到纳秒时间戳。
func nextRuntimeID(prefix string) string {
	var value [12]byte
	if _, err := rand.Read(value[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(value[:])
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}
