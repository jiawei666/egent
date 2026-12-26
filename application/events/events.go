package events

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"

	"github.com/jiawei666/egent/application/runtime"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// Events 是会话事件的订阅与广播入口。
//
// 每个会话在首次订阅时建立事件 Hub，广播与订阅者管理都在 Hub 自己的锁里；
// 用例包只把轮次句柄交给 DrainTurn 消费事件流。
type Events struct {
	// mu 保护会话 Hub 映射。
	mu sync.RWMutex
	// hubs 按会话标识保存事件 Hub。
	hubs map[string]*sessionEventHub
}

// New 创建事件广播入口。
func New() *Events {
	return &Events{hubs: make(map[string]*sessionEventHub)}
}

// defaultSubscriberChannel 是单个会话订阅者的默认缓冲事件数。
const defaultSubscriberChannel = 256

// SessionSubscription 接收一个会话的事件。
//
// 订阅只从创建时刻开始接收，之前已经发布的事件不会重放。
type SessionSubscription struct {
	// hub 是订阅所属的会话事件 Hub。
	hub *sessionEventHub
	// id 是订阅者在 Hub 内的唯一标识。
	id uint64
	// events 是向订阅者交付事件的缓冲通道。
	events chan agentturn.SessionEvent
	// closedCh 在订阅结束时关闭，用于停止上下文监听协程。
	closedCh chan struct{}

	// mu 保护结束状态和结束原因。
	mu sync.RWMutex
	// err 是订阅关闭的原因；主动关闭时为空。
	err error
	// closed 表示订阅已经结束。
	closed bool
}

// Events 返回订阅事件通道。
//
// 调用 Close、订阅上下文取消或订阅者积压过多时，该通道会关闭。
func (s *SessionSubscription) Events() <-chan agentturn.SessionEvent {
	if s == nil {
		return nil
	}
	return s.events
}

// Err 返回订阅关闭的原因；正常主动关闭返回 nil。
func (s *SessionSubscription) Err() error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.err
}

// Close 停止订阅，可以安全地重复调用。
func (s *SessionSubscription) Close() {
	if s == nil || s.hub == nil {
		return
	}
	s.hub.unsubscribe(s.id, nil)
}

// finish 在 Hub 锁内结束订阅并关闭事件通道与监听通道。
func (s *SessionSubscription) finish(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.err = err
	close(s.events)
	close(s.closedCh)
}

// sessionEventHub 向一个会话的多个订阅者广播轮次事件。
type sessionEventHub struct {
	// mu 串行化订阅变更和事件发布。
	mu sync.Mutex
	// subscribers 保存当前活跃订阅者。
	subscribers map[uint64]*SessionSubscription
	// nextSubscriberID 分配订阅者标识。
	nextSubscriberID uint64
	// nextDeliverySeq 分配投递序号。
	nextDeliverySeq uint64
}

// newSessionEventHub 创建没有订阅者的会话事件 Hub。
func newSessionEventHub() *sessionEventHub {
	return &sessionEventHub{
		subscribers: make(map[uint64]*SessionSubscription),
	}
}

// subscribe 注册一个订阅者，并在上下文取消时自动解除订阅。
func (h *sessionEventHub) subscribe(ctx context.Context) *SessionSubscription {
	h.mu.Lock()
	h.nextSubscriberID++
	subscription := &SessionSubscription{
		hub:      h,
		id:       h.nextSubscriberID,
		events:   make(chan agentturn.SessionEvent, defaultSubscriberChannel),
		closedCh: make(chan struct{}),
	}
	h.subscribers[subscription.id] = subscription
	h.mu.Unlock()

	if done := ctx.Done(); done != nil {
		go func() {
			select {
			case <-done:
				h.unsubscribe(subscription.id, ctx.Err())
			case <-subscription.closedCh:
				// 订阅已经由 Close 或 Hub 主动结束，无需再次清理。
			}
		}()
	}
	return subscription
}

// unsubscribe 移除订阅者并以其结束原因关闭订阅。
func (h *sessionEventHub) unsubscribe(id uint64, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	subscription := h.subscribers[id]
	if subscription == nil {
		return
	}
	delete(h.subscribers, id)
	subscription.finish(err)
}

// publish 将同一事件广播给所有活跃订阅者。
func (h *sessionEventHub) publish(
	info agentturn.TurnInfo,
	event agentturn.TurnEvent,
) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subscribers) == 0 {
		return
	}

	h.nextDeliverySeq++
	delivery := agentturn.SessionEvent{
		SessionID:   info.SessionID,
		DeliverySeq: h.nextDeliverySeq,
		Info:        info,
		Event:       event,
	}
	for id, subscription := range h.subscribers {
		select {
		case subscription.events <- delivery:
		default:
			// 不阻塞轮次主循环：订阅者缓冲已满时将其判定为滞后并主动断开。
			delete(h.subscribers, id)
			subscription.finish(apperrors.ErrRuntimeSubscriberLagged)
		}
	}
}

// SubscribeSession 订阅指定会话在此调用之后发布的事件。
//
// 若要收到完整轮次，应在 StartTurn 之前订阅。
func (m *Events) SubscribeSession(
	ctx context.Context,
	sessionID string,
) (*SessionSubscription, error) {
	if ctx == nil {
		return nil, fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}

	m.mu.Lock()
	hub := m.hubs[sessionID]
	if hub == nil {
		hub = newSessionEventHub()
		m.hubs[sessionID] = hub
	}
	m.mu.Unlock()
	return hub.subscribe(ctx), nil
}

// publishSessionEvent 将轮次事件发布到对应会话的 Hub（如果存在）。
func (m *Events) publishSessionEvent(
	info agentturn.TurnInfo,
	event agentturn.TurnEvent,
) {
	m.mu.RLock()
	hub := m.hubs[info.SessionID]
	m.mu.RUnlock()
	if hub != nil {
		hub.publish(info, event)
	}
}

// DrainTurn 消费 Agent 的单消费者事件流，向会话订阅者广播并结算轮次。
//
// 事件流结束意味着 Agent 协程已经停下（含它自己的持久化），因此这里关闭
// drained，作为退出时可以安全关闭仓储的信号。
func (m *Events) DrainTurn(handle *runtime.TurnHandle) {
	defer handle.CloseDrained()
	info := handle.Info()
	for {
		event, err := handle.Recv(context.Background())
		if err != nil {
			if err == io.EOF {
				handle.Finish(nil, io.ErrUnexpectedEOF)
			} else {
				handle.Finish(nil, err)
			}
			return
		}

		m.publishSessionEvent(info, event)
		switch event.Type {
		case agentturn.EventToolStarted:
			if event.ToolCall != nil {
				slog.Info(
					"tool started",
					"session_id", info.SessionID,
					"turn_id", info.TurnID,
					"step", event.StepIndex,
					"tool", event.ToolCall.Name,
					"call_id", event.ToolCall.CallID,
				)
			}
		case agentturn.EventToolCompleted:
			if event.ToolCall != nil && event.ToolResult != nil {
				if event.ToolResult.IsError {
					slog.Warn(
						"tool completed",
						"session_id", info.SessionID,
						"turn_id", info.TurnID,
						"step", event.StepIndex,
						"tool", event.ToolCall.Name,
						"call_id", event.ToolCall.CallID,
						"is_error", true,
					)
				} else {
					slog.Info(
						"tool completed",
						"session_id", info.SessionID,
						"turn_id", info.TurnID,
						"step", event.StepIndex,
						"tool", event.ToolCall.Name,
						"call_id", event.ToolCall.CallID,
						"is_error", false,
					)
				}
			}
		case agentturn.EventContextCompacted:
			slog.Info(
				"context compacted",
				"session_id", info.SessionID,
				"turn_id", info.TurnID,
				"step", event.StepIndex,
			)
		case agentturn.EventContextCompactionFailed:
			slog.Error(
				"context compaction failed",
				"session_id", info.SessionID,
				"turn_id", info.TurnID,
				"step", event.StepIndex,
				"error", event.Err,
			)
		case agentturn.EventModelRetry:
			if event.Retry != nil {
				slog.Warn(
					"model request retry",
					"session_id", info.SessionID,
					"turn_id", info.TurnID,
					"step", event.StepIndex,
					"attempt", event.Retry.Attempt,
					"max_attempts", event.Retry.MaxAttempts,
					"delay", event.Retry.Delay,
					"error", event.Retry.Err,
				)
			}
		case agentturn.EventStepFailed:
			slog.Error(
				"step failed",
				"session_id", info.SessionID,
				"turn_id", info.TurnID,
				"step", event.StepIndex,
				"error", event.Err,
			)
		case agentturn.EventTurnCompleted:
			handle.Finish(event.Result, nil)
			return
		case agentturn.EventTurnFailed:
			if event.Err == nil {
				handle.Finish(nil, fmt.Errorf("agent: failed event has no error"))
			} else {
				handle.Finish(nil, event.Err)
			}
			return
		}
	}
}
