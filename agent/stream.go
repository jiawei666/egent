package agent

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/jiawei666/egent/domain"
)

// EventStream is a single-consumer stream of Agent events.
type EventStream struct {
	events <-chan domain.TurnEvent
	cancel context.CancelFunc
}

func newEventStream(
	ctx context.Context,
	turnID string,
) (context.Context, *EventStream, *eventWriter) {
	turnCtx, cancel := context.WithCancel(ctx)
	events := make(chan domain.TurnEvent, 64)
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

// Recv returns the next event. It returns io.EOF after the turn has terminated.
func (s *EventStream) Recv(ctx context.Context) (domain.TurnEvent, error) {
	select {
	case <-ctx.Done():
		return domain.TurnEvent{}, ctx.Err()
	case event, ok := <-s.events:
		if !ok {
			return domain.TurnEvent{}, io.EOF
		}
		return event, nil
	}
}

// Close cancels the underlying turn.
func (s *EventStream) Close() error {
	s.cancel()
	return nil
}

// Collect consumes the stream until its terminal event.
func (s *EventStream) Collect(ctx context.Context) (domain.TurnResult, error) {
	defer s.Close()

	for {
		event, err := s.Recv(ctx)
		if err != nil {
			if err == io.EOF {
				return domain.TurnResult{}, io.ErrUnexpectedEOF
			}
			return domain.TurnResult{}, err
		}
		switch event.Type {
		case domain.EventTurnCompleted:
			if event.Result == nil {
				return domain.TurnResult{}, fmt.Errorf("agent: completed event has no result")
			}
			return *event.Result, nil
		case domain.EventTurnFailed:
			if event.Err == nil {
				return domain.TurnResult{}, fmt.Errorf("agent: failed event has no error")
			}
			return domain.TurnResult{}, event.Err
		}
	}
}

// Wait is an alias for Collect.
func (s *EventStream) Wait(ctx context.Context) (domain.TurnResult, error) {
	return s.Collect(ctx)
}

type eventWriter struct {
	ctx      context.Context
	turnID   string
	events   chan<- domain.TurnEvent
	sequence uint64
	terminal bool
	closed   bool
}

func (w *eventWriter) emit(event domain.TurnEvent) bool {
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

func (w *eventWriter) complete(result domain.TurnResult) {
	if w.terminal {
		return
	}
	w.terminal = true
	w.emitTerminal(domain.TurnEvent{
		Type:   domain.EventTurnCompleted,
		Result: &result,
	})
}

func (w *eventWriter) fail(err error) {
	if w.terminal {
		return
	}
	w.terminal = true
	w.emitTerminal(domain.TurnEvent{
		Type: domain.EventTurnFailed,
		Err:  err,
	})
}

func (w *eventWriter) emitTerminal(event domain.TurnEvent) {
	w.sequence++
	event.TurnID = w.turnID
	event.Sequence = w.sequence
	event.OccurredAt = time.Now()
	select {
	case w.events <- event:
	case <-w.ctx.Done():
	}
}

func (w *eventWriter) close() {
	if w.closed {
		return
	}
	w.closed = true
	close(w.events)
}
