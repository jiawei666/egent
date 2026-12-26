package agent

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// EventStream 是 Agent 轮次的单消费者事件流。
type EventStream struct {
	// events 是只由 Runtime 或 Collect 读取的事件通道。
	events <-chan agentturn.TurnEvent
	// cancel 用于停止底层轮次及其上下文。
	cancel context.CancelFunc
}

// newEventStream 创建轮次上下文、事件流和事件写入器。
func newEventStream(
	ctx context.Context,
	turnID string,
) (context.Context, *EventStream, *eventWriter) {
	turnCtx, cancel := context.WithCancel(ctx)
	events := make(chan agentturn.TurnEvent, 64)
	stream := &EventStream{
		events: events,
		cancel: cancel,
	}
	writer := &eventWriter{
		ctx:    turnCtx,
		turnID: turnID,
		events: events,
	}
	return turnCtx, stream, writer
}

// Recv 返回下一条事件；轮次结束后返回 io.EOF。
func (s *EventStream) Recv(ctx context.Context) (agentturn.TurnEvent, error) {
	select {
	case <-ctx.Done():
		return agentturn.TurnEvent{}, ctx.Err()
	case event, ok := <-s.events:
		if !ok {
			return agentturn.TurnEvent{}, io.EOF
		}
		return event, nil
	}
}

// Close 取消底层轮次。
func (s *EventStream) Close() error {
	s.cancel()
	return nil
}

// Collect 持续消费事件流，直到收到成功或失败的终态事件。
func (s *EventStream) Collect(ctx context.Context) (agentturn.TurnResult, error) {
	defer s.Close()

	for {
		event, err := s.Recv(ctx)
		if err != nil {
			if err == io.EOF {
				return agentturn.TurnResult{}, io.ErrUnexpectedEOF
			}
			return agentturn.TurnResult{}, err
		}
		switch event.Type {
		case agentturn.EventTurnCompleted:
			if event.Result == nil {
				return agentturn.TurnResult{}, fmt.Errorf("agent: completed event has no result")
			}
			return *event.Result, nil
		case agentturn.EventTurnFailed:
			if event.Err == nil {
				return agentturn.TurnResult{}, fmt.Errorf("agent: failed event has no error")
			}
			return agentturn.TurnResult{}, event.Err
		}
	}
}

// Wait 是 Collect 的别名。
func (s *EventStream) Wait(ctx context.Context) (agentturn.TurnResult, error) {
	return s.Collect(ctx)
}

// eventWriter 串行化轮次事件、分配事件序号并保证只写入一个终态事件。
type eventWriter struct {
	// ctx 是轮次上下文，取消后会停止阻塞写入。
	ctx context.Context
	// turnID 是写入器补全到每条事件上的轮次标识。
	turnID string
	// events 是事件流使用的可写通道。
	events chan<- agentturn.TurnEvent
	// mu 保护序号、终态和关闭状态。
	mu sync.Mutex
	// sequence 是当前轮次事件序号。
	sequence uint64
	// terminal 表示终态事件已经写入。
	terminal bool
	// closed 表示事件通道已经关闭。
	closed bool
}

// emit 加锁发布一条非终态事件，并报告是否成功写入。
func (w *eventWriter) emit(event agentturn.TurnEvent) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.emitLocked(event)
}

// emitLocked 在已持锁状态下补全事件元数据并写入通道。
func (w *eventWriter) emitLocked(event agentturn.TurnEvent) bool {
	if w.terminal || w.closed {
		return false
	}
	w.sequence++
	event.TurnID = w.turnID
	event.Sequence = w.sequence
	event.OccurredAt = time.Now()
	select {
	case w.events <- event:
		return true
	case <-w.ctx.Done():
		return false
	}
}

// complete 发布唯一的成功终态事件。
func (w *eventWriter) complete(result agentturn.TurnResult) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.terminal {
		return
	}
	w.terminal = true
	w.emitTerminalLocked(agentturn.TurnEvent{
		Type:   agentturn.EventTurnCompleted,
		Result: &result,
	})
}

// fail 发布唯一的失败终态事件。
func (w *eventWriter) fail(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.terminal {
		return
	}
	w.terminal = true
	w.emitTerminalLocked(agentturn.TurnEvent{
		Type: agentturn.EventTurnFailed,
		Err:  err,
	})
}

// emitTerminalLocked 在已持锁状态下写入终态事件，即使通道阻塞也响应取消。
func (w *eventWriter) emitTerminalLocked(event agentturn.TurnEvent) {
	w.sequence++
	event.TurnID = w.turnID
	event.Sequence = w.sequence
	event.OccurredAt = time.Now()
	select {
	case w.events <- event:
	case <-w.ctx.Done():
	}
}

// close 关闭事件通道；重复调用不会重复关闭。
func (w *eventWriter) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.closed = true
	close(w.events)
}
