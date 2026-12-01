package runtime

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TestSessionSubscriptionBroadcastsToMultipleSubscribers 验证同一会话事件可广播给多个订阅者。
func TestSessionSubscriptionBroadcastsToMultipleSubscribers(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	testAgent := newTestAgent(t)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-broadcast", domain.AgentTypeMain)
	first, err := manager.SubscribeSession(context.Background(), "session-broadcast")
	if err != nil {
		t.Fatalf("SubscribeSession(first) error = %v", err)
	}
	defer first.Close()
	second, err := manager.SubscribeSession(context.Background(), "session-broadcast")
	if err != nil {
		t.Fatalf("SubscribeSession(second) error = %v", err)
	}
	defer second.Close()

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-broadcast",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}

	firstEvents := collectTerminalSessionEvents(t, first)
	secondEvents := collectTerminalSessionEvents(t, second)
	if len(firstEvents) != len(secondEvents) {
		t.Fatalf(
			"event counts differ: first=%d second=%d",
			len(firstEvents),
			len(secondEvents),
		)
	}
	for index := range firstEvents {
		if firstEvents[index].DeliverySeq != secondEvents[index].DeliverySeq {
			t.Fatalf(
				"event %d delivery sequence = %d, want %d",
				index,
				firstEvents[index].DeliverySeq,
				secondEvents[index].DeliverySeq,
			)
		}
		if firstEvents[index].Event.Type != secondEvents[index].Event.Type {
			t.Fatalf(
				"event %d type = %q, want %q",
				index,
				firstEvents[index].Event.Type,
				secondEvents[index].Event.Type,
			)
		}
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
}

// TestManagerTurnCompletesWithoutSubscribers 验证没有订阅者时轮次仍能正常完成。
func TestManagerTurnCompletesWithoutSubscribers(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	testAgent := newTestAgent(t)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-no-subscriber", domain.AgentTypeMain)
	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-no-subscriber",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hello")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	outcome, err := handle.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if outcome.Status != TurnCompleted {
		t.Fatalf("status = %q, want %q", outcome.Status, TurnCompleted)
	}
}

// TestSessionSubscriptionClosesWhenSubscriberLags 验证滞后订阅者会被关闭并返回原因。
func TestSessionSubscriptionClosesWhenSubscriberLags(t *testing.T) {
	t.Parallel()

	hub := newSessionEventHub()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	subscription := hub.subscribe(ctx)
	info := TurnInfo{SessionID: "session-lag"}

	for index := 0; index < defaultSubscriberChannel+1; index++ {
		hub.publish(info, domain.TurnEvent{
			Type:     domain.EventStepStarted,
			Sequence: uint64(index + 1),
		})
	}
	if !errors.Is(subscription.Err(), apperrors.ErrRuntimeSubscriberLagged) {
		t.Fatalf("Err() = %v, want ErrRuntimeSubscriberLagged", subscription.Err())
	}

	received := 0
	for range subscription.Events() {
		received++
	}
	if received != defaultSubscriberChannel {
		t.Fatalf(
			"buffered events = %d, want %d",
			received,
			defaultSubscriberChannel,
		)
	}
}

// TestSessionSubscriptionClosesWhenContextIsCanceled 验证订阅上下文取消会关闭订阅。
func TestSessionSubscriptionClosesWhenContextIsCanceled(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	ctx, cancel := context.WithCancel(context.Background())
	subscription, err := manager.SubscribeSession(ctx, "session-cancel-subscription")
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}

	cancel()
	select {
	case _, ok := <-subscription.Events():
		if ok {
			t.Fatal("received an event after context cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("subscription did not close after context cancellation")
	}
	if !errors.Is(subscription.Err(), context.Canceled) {
		t.Fatalf("Err() = %v, want context.Canceled", subscription.Err())
	}
}

// collectTerminalSessionEvents 收集事件直到会话轮次终态或测试超时。
func collectTerminalSessionEvents(
	t *testing.T,
	subscription *SessionSubscription,
) []SessionEvent {
	t.Helper()

	var events []SessionEvent
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case event, ok := <-subscription.Events():
			if !ok {
				t.Fatalf(
					"subscription closed before terminal event: %v",
					subscription.Err(),
				)
			}
			events = append(events, event)
			switch event.Event.Type {
			case domain.EventTurnCompleted, domain.EventTurnFailed:
				return events
			}
		case <-timeout.C:
			t.Fatal("timed out waiting for terminal event")
		}
	}
}

// TestSessionEventDeliveryOrder 验证单订阅者按发布顺序收到事件。
func TestSessionEventDeliveryOrder(t *testing.T) {
	t.Parallel()

	hub := newSessionEventHub()
	subscription := hub.subscribe(context.Background())
	defer subscription.Close()
	info := TurnInfo{SessionID: "session-order"}
	for index := 0; index < 3; index++ {
		hub.publish(info, domain.TurnEvent{
			Type:     domain.EventStepStarted,
			Sequence: uint64(index + 1),
		})
	}

	var sequences []uint64
	for index := 0; index < 3; index++ {
		event := <-subscription.Events()
		sequences = append(sequences, event.DeliverySeq)
	}
	if want := []uint64{1, 2, 3}; !reflect.DeepEqual(sequences, want) {
		t.Fatalf("delivery sequences = %#v, want %#v", sequences, want)
	}
}
