package client

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// clientIDHeader 只标识本次客户端实例，不承担认证。
const clientIDHeader = "Egent-Client-Id"

// controlHeader 随变更响应和 GetInfo 传递持有权状态与生命周期通知。
const controlHeader = "Egent-Session-Control"

// sessionControl 在首次持有后维持心跳，不依赖会话订阅或轮次。
type sessionControl struct {
	// id 是当前实例的随机标识。
	id string
	// system 发送生命周期通知，不经过自身的拦截器。
	system egentv2connect.SystemServiceClient
	// start 只启动一次心跳。
	start sync.Once
	// stop 保证重复退出安全。
	stop sync.Once
	// done 在退出时关闭。
	done chan struct{}
}

// intercept 在客户端的所有一元调用上附带同一实例标识。
func (c *sessionControl) intercept(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		select {
		case <-c.done:
			return nil, connect.NewError(connect.CodeCanceled, errors.New("client disconnected"))
		default:
		}
		req.Header().Set(clientIDHeader, c.id)
		resp, err := next(ctx, req)
		if err == nil && resp.Header().Get(controlHeader) == "held" {
			c.start.Do(func() { go c.heartbeat() })
		}
		return resp, err
	}
}

// heartbeat 只续期已有持有权，超时后不会主动抢回会话。
func (c *sessionControl) heartbeat() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			c.notify("heartbeat")
		}
	}
}

// notify 在独立的短超时内发送通知；连接不可用时服务端会自动回收。
func (c *sessionControl) notify(action string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req := connect.NewRequest(&egentv2.GetInfoRequest{})
	req.Header().Set(clientIDHeader, c.id)
	req.Header().Set(controlHeader, action)
	_, _ = c.system.GetInfo(ctx, req)
}

// Disconnect 释放当前实例持有的全部会话，保留内核和已接受的轮次。重连请用 New。
func (c *Client) Disconnect() {
	c.control.stop.Do(func() {
		close(c.control.done)
		c.control.notify("disconnect")
	})
}
