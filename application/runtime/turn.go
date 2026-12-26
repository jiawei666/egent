package runtime

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/jiawei666/egent/application/agent"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// TurnHandle 持有一个轮次的状态，并向调用方提供状态、等待、取消与输入投递。
type TurnHandle struct {
	// turn 的身份和开始时间固定，读取时无需加锁。
	turn *agentturn.Turn
	// stream 是只由事件广播消费的 Agent 事件流。
	stream agent.TurnStream
	// onFinish 在轮次结算时执行用例的收尾逻辑。
	onFinish func(*TurnHandle, agentturn.TurnOutcome)
	// onEnqueue 在输入进入收件箱时同步更新会话缓存。
	onEnqueue func(agentturn.InboxTarget, []convmessage.Message)

	// mu 同步轮次状态读写与输入投递。
	mu sync.RWMutex

	// done 在轮次结算后关闭。
	done chan struct{}
	// drained 在事件流消费完、Agent 协程停下后关闭。
	//
	// 结算比事件流结束更早：取消轮次时句柄立即结算，而 Agent 协程还在把
	// 已经产生的消息写完。退出时先取消再等这个信号，才能保证关闭数据库时
	// 没有正在写库的协程。
	drained chan struct{}
}

// NewTurnHandle 创建一个处于运行状态的轮次句柄。
func NewTurnHandle(
	turn *agentturn.Turn,
	stream agent.TurnStream,
	onFinish func(*TurnHandle, agentturn.TurnOutcome),
	onEnqueue func(agentturn.InboxTarget, []convmessage.Message),
) *TurnHandle {
	return &TurnHandle{
		turn:      turn,
		stream:    stream,
		onFinish:  onFinish,
		onEnqueue: onEnqueue,
		done:      make(chan struct{}),
		drained:   make(chan struct{}),
	}
}

// RecordedTurn 按持久记录构造只读句柄，供重启后的同键重试读取接受凭据。
//
// 记录对应的执行不归本进程所有：Wait 立即返回记录里的终态。单实例下启动恢复
// 已把遗留的运行中轮次标记为中断，读到 running 只会是记录与锁不一致。
func RecordedTurn(record agentturn.TurnRecord) *TurnHandle {
	done := make(chan struct{})
	close(done)
	drained := make(chan struct{})
	close(drained)
	return &TurnHandle{
		turn:    agentturn.RestoreTurn(record),
		done:    done,
		drained: drained,
	}
}

// Info 返回轮次身份信息。
func (h *TurnHandle) Info() agentturn.TurnInfo {
	return h.turn.Info()
}

// Status 返回轮次当前状态。
func (h *TurnHandle) Status() agentturn.TurnStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.turn.Status()
}

// StartedAt 返回轮次开始时间。
func (h *TurnHandle) StartedAt() time.Time {
	return h.turn.StartedAt()
}

// Wait 等待轮次结算，或在上下文取消时提前返回。
func (h *TurnHandle) Wait(ctx context.Context) (agentturn.TurnOutcome, error) {
	if ctx == nil {
		return agentturn.TurnOutcome{}, fmt.Errorf("runtime: context is nil")
	}

	select {
	case <-ctx.Done():
		return agentturn.TurnOutcome{}, ctx.Err()
	case <-h.done:
		h.mu.RLock()
		defer h.mu.RUnlock()
		outcome := h.turn.Outcome()
		return outcome, outcome.Err
	}
}

// Finish 原子地结算轮次终态、执行收尾回调并唤醒等待者。
func (h *TurnHandle) Finish(result *agentturn.TurnResult, err error) bool {
	finishedAt := time.Now()
	h.mu.Lock()
	if !h.turn.Finish(result, err, finishedAt) {
		h.mu.Unlock()
		return false
	}
	outcome := h.turn.Outcome()
	onFinish := h.onFinish
	h.mu.Unlock()

	logger := slog.With(
		"session_id", outcome.Info.SessionID,
		"turn_id", outcome.Info.TurnID,
		"turn_sequence", outcome.Info.TurnSequence,
		"agent_type", outcome.Info.AgentType,
		"duration", outcome.FinishedAt.Sub(outcome.StartedAt),
	)
	switch outcome.Status {
	case agentturn.TurnStatusCompleted:
		logger.Info("turn completed")
	case agentturn.TurnStatusCanceled:
		logger.Info("turn canceled")
	default:
		logger.Error("turn failed", "error", outcome.Err)
	}

	if onFinish != nil {
		onFinish(h, outcome)
	}
	close(h.done)
	return true
}

// Cancel 把未结束轮次标记为取消并关闭底层事件流。
func (h *TurnHandle) Cancel() error {
	h.mu.Lock()
	if !h.turn.Cancel() {
		h.mu.Unlock()
		return nil
	}
	stream := h.stream
	h.mu.Unlock()

	if stream != nil {
		_ = stream.Close()
	}
	h.Finish(nil, context.Canceled)
	return nil
}

// CheckInput 报告轮次当前能否接收投递到给定目标的输入。
func (h *TurnHandle) CheckInput(target agentturn.InboxTarget) error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.turn.CheckInput(target)
}

// Enqueue 将输入投递给轮次，并把缓存更新放在同一临界区。
func (h *TurnHandle) Enqueue(target agentturn.InboxTarget, messages ...convmessage.Message) error {
	if len(messages) == 0 {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.turn.Enqueue(target, messages...); err != nil {
		return err
	}
	if h.onEnqueue != nil {
		h.onEnqueue(target, CloneMessages(messages))
	}
	return nil
}

// PlanFinish 按轮次规则安排收尾：遗留输入优先于目标续行。调用方在轮次结算后调用。
func (h *TurnHandle) PlanFinish(
	pending []convmessage.Message,
	resumable bool,
) (agentturn.FinishAction, []convmessage.Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.turn.PlanFinish(pending, resumable)
}

// Recv 返回事件流的下一条事件；轮次结束后返回 io.EOF。
func (h *TurnHandle) Recv(ctx context.Context) (agentturn.TurnEvent, error) {
	if h.stream == nil {
		return agentturn.TurnEvent{}, io.EOF
	}
	return h.stream.Recv(ctx)
}

// CloseDrained 标记 Agent 协程已经停下，退出排空可以继续。
func (h *TurnHandle) CloseDrained() {
	close(h.drained)
}

// WaitDrained 等待 Agent 协程消费完事件流；超时只记录告警。
//
// 句柄结算会先于事件流结束，所以这里先等 done 再等 drained，把「轮次已收盘」
// 和「协程已停手」两个时间点分开。
func (h *TurnHandle) WaitDrained(ctx context.Context, timeout time.Duration) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-h.done:
	case <-ctx.Done():
		return
	}
	select {
	case <-h.drained:
	case <-ctx.Done():
		slog.Warn(
			"turn did not stop before shutdown timeout",
			"session_id", h.Info().SessionID,
			"turn_id", h.Info().TurnID,
			"timeout", timeout,
		)
	}
}
