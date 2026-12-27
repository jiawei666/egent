package server

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// 客户端标识只用于区分实例，不是认证凭据。GetInfo 携带心跳或退出通知。
const (
	// clientIDHeader 标记发起请求的客户端实例。
	clientIDHeader = "Egent-Client-Id"
	// controlHeader 传递持有权状态与客户端生命周期通知。
	controlHeader = "Egent-Session-Control"
	// controlTimeout 为异常断开保留数次心跳的余量。
	controlTimeout = 20 * time.Second
)

// SessionControl 在同一内核的所有变更入口间共享，独立于轮次执行。
//
// 由装配方构造一次并交给检查持有权的服务，协议层内部只认这个指针。
type SessionControl struct {
	// mu 只保护持有权，不跨内核调用加锁。
	mu sync.Mutex
	// owners 按会话标识记录当前持有者。
	owners map[string]*owner
}

// owner 在首次成功变更后保持到客户端退出、心跳超时或显式接管。
type owner struct {
	// id 为空时只为一次匿名变更互斥。
	id string
	// active 统计尚未返回的变更，退出时必须等它们完成才能交接。
	active int
	// taking 记录正在接管的客户端，校验期间原持有者仍可续期。
	taking string
	// held 表示至少一次变更成功。
	held bool
	// timer 在异常断开后释放持有权。
	timer *time.Timer
}

// NewSessionControl 创建空的客户端持有权表。
func NewSessionControl() *SessionControl {
	return &SessionControl{owners: make(map[string]*owner)}
}

// Intercept 让会话、目标、压缩及仅带轮次标识的变更遵循同一持有规则。
func (c *SessionControl) Intercept(turns *TurnService) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			id := req.Header().Get(clientIDHeader)
			var session string
			switch msg := req.Any().(type) {
			case *egentv2.GetInfoRequest:
				c.notify(id, req.Header().Get(controlHeader))
				return next(ctx, req)
			case *egentv2.InjectInputRequest, *egentv2.CancelTurnRequest:
				record, err := turns.turnRecord(ctx, msg.(interface{ GetTurnId() string }).GetTurnId())
				if err != nil {
					return nil, err
				}
				session = record.SessionID
			case *egentv2.HoldSessionRequest, *egentv2.CloseSessionRequest, *egentv2.StartTurnRequest,
				*egentv2.CompactSessionRequest, *egentv2.CreateGoalRequest, *egentv2.UpdateGoalObjectiveRequest,
				*egentv2.PauseGoalRequest, *egentv2.ResumeGoalRequest, *egentv2.ClearGoalRequest:
				session = msg.(interface{ GetSessionId() string }).GetSessionId()
			default:
				return next(ctx, req)
			}
			session = strings.TrimSpace(session)
			if session == "" {
				return nil, invalidArgument("session_id is required")
			}
			_, hold := req.Any().(*egentv2.HoldSessionRequest)
			if hold && strings.TrimSpace(id) == "" {
				return nil, invalidArgument("HoldSession requires Egent-Client-Id")
			}
			takeover := hold && req.Header().Get(controlHeader) == "takeover"
			if !c.begin(session, id, takeover) {
				return nil, precondition(errors.New("session is occupied by another client"), egentv2.Reason_REASON_SESSION_OCCUPIED)
			}
			success := false
			defer func() { c.finish(session, success) }()
			resp, err := next(ctx, req)
			if takeover && err == nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err == nil && id != "" {
				success = true
				resp.Header().Set(controlHeader, "held")
			}
			return resp, err
		}
	}
}

// begin 先占位再执行，匿名请求之间也不能共享持有权。
func (c *SessionControl) begin(session, id string, takeover bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	o := c.owners[session]
	if o == nil {
		o = c.newOwner(session, id)
	} else if o.taking != "" || id == "" {
		return false
	} else if o.id != id {
		if !takeover || o.active != 0 {
			return false
		}
		o.taking = id
	}
	o.active++
	return true
}

// newOwner 在锁内创建持有者，旧计时器不能释放新持有者。
func (c *SessionControl) newOwner(session, id string) *owner {
	o := &owner{id: id}
	c.owners[session] = o
	if id != "" {
		o.timer = time.AfterFunc(controlTimeout, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.owners[session] == o {
				c.release(session, o)
			}
		})
	}
	return o
}

// finish 校验成功才交接，失败保留原持有权或撤销首次占位。
func (c *SessionControl) finish(session string, success bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	o := c.owners[session]
	o.active--
	if id := o.taking; id != "" {
		o.taking = ""
		if success {
			c.release(session, o)
			o = c.newOwner(session, id)
		}
	}
	o.held = o.held || success
	if o.active == 0 && (!o.held || o.id == "") {
		c.release(session, o)
	}
}

// release 在锁内停止心跳计时并等待在途变更结束。
func (c *SessionControl) release(session string, o *owner) {
	if o.timer != nil {
		o.timer.Stop()
	}
	o.id = ""
	if o.active == 0 {
		delete(c.owners, session)
	}
}

// notify 在一次通知中处理该客户端持有的全部会话。
func (c *SessionControl) notify(id, action string) {
	if id == "" || action == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for session, o := range c.owners {
		if action == "disconnect" && o.taking == id {
			o.taking = ""
		}
		if o.id == id {
			switch action {
			case "heartbeat":
				o.timer.Reset(controlTimeout)
			case "disconnect":
				c.release(session, o)
			}
		}
	}
}

// occupancy 从当前客户端的视角读取占用，沿用协议的其他持有者枚举。
func (c *SessionControl) occupancy(session, id string) egentv2.Occupancy {
	if c == nil {
		return egentv2.Occupancy_OCCUPANCY_FREE
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	o := c.owners[strings.TrimSpace(session)]
	switch {
	case o == nil:
		return egentv2.Occupancy_OCCUPANCY_FREE
	case id != "" && o.id == id:
		return egentv2.Occupancy_OCCUPANCY_LOCAL
	default:
		return egentv2.Occupancy_OCCUPANCY_OTHER_KERNEL
	}
}
