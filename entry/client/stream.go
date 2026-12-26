package client

import (
	"context"
	"errors"
	"io"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// SubscribeSession 订阅会话事件流。
//
// 首帧是就绪快照，客户端丢弃它：调用方已经从 LoadSession 拿到过同一信息。
// 订阅断开（例如服务端判定滞后）会以 Err 暴露原因。
func (c *Client) SubscribeSession(
	ctx context.Context,
	sessionID string,
) (EventStream, error) {
	req := connect.NewRequest(&egentv2.WatchEventsRequest{SessionId: sessionID})
	req.Header().Set(clientIDHeader, c.control.id)
	stream, err := c.events.WatchEvents(ctx, req)
	if err != nil {
		return nil, err
	}
	if stream.Receive() {
		_ = stream.Msg()
	} else if err := stream.Err(); err != nil && !errors.Is(err, io.EOF) {
		_ = stream.Close()
		return nil, err
	}
	subscription := &eventStream{
		stream:  stream,
		events:  make(chan *egentv2.SessionEvent, 64),
		done:    make(chan struct{}),
		closing: make(chan struct{}),
	}
	go subscription.pump()
	return subscription, nil
}

// eventStream 把 Connect 服务端流适配成协议事件通道。
type eventStream struct {
	// stream 是底层流。
	stream *connect.ServerStreamForClient[egentv2.WatchEventsResponse]
	// events 是投递通道。
	events chan *egentv2.SessionEvent
	// done 在结束协程退出时关闭。
	done chan struct{}
	// closing 在 Close 时关闭，用于让投递协程退出。
	closing chan struct{}
	// err 是结束原因。
	err error
}

// Events 返回事件通道。
func (s *eventStream) Events() <-chan *egentv2.SessionEvent { return s.events }

// Err 返回结束原因。
func (s *eventStream) Err() error { return s.err }

// Close 结束订阅。
//
// 不等待投递协程：消费者可能已经停读，等待会永久阻塞。协程看到 closing
// 就退出并关闭事件通道。
func (s *eventStream) Close() {
	close(s.closing)
	_ = s.stream.Close()
}

// pump 持续读取事件直到流结束。
func (s *eventStream) pump() {
	defer close(s.done)
	defer close(s.events)
	for s.stream.Receive() {
		message := s.stream.Msg()
		event := message.GetEvent()
		if event == nil {
			continue
		}
		select {
		case s.events <- event:
		case <-s.closing:
			return
		}
	}
	if err := s.stream.Err(); err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
}

// EventStream 是会话事件的订阅流。
type EventStream interface {
	// Events 返回协议会话事件通道。
	Events() <-chan *egentv2.SessionEvent
	// Err 返回订阅关闭的原因。
	Err() error
	// Close 结束订阅。
	Close()
}
