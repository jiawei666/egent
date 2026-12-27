package server

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// Test客户端持有权显式交接 在拦截器内嵌套请求，确定性地覆盖变更在途时的接管。
func Test客户端持有权显式交接(t *testing.T) {
	control := NewSessionControl()
	defer control.notify("desktop", "disconnect")
	defer control.notify("mobile", "disconnect")
	call := func(id, action string, req connect.AnyRequest, validate func() error) error {
		req.Header().Set(clientIDHeader, id)
		req.Header().Set(controlHeader, action)
		handler := control.Intercept(nil)(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
			if validate != nil {
				if err := validate(); err != nil {
					return nil, err
				}
			}
			return connect.NewResponse(&egentv2.HoldSessionResponse{}), nil
		})
		_, err := handler(t.Context(), req)
		return err
	}
	hold := func(id, action string, validate func() error) error {
		return call(id, action, connect.NewRequest(&egentv2.HoldSessionRequest{SessionId: "s"}), validate)
	}
	occupied := func(err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("应拒绝占用中的请求，得到 %v", err)
		}
	}
	if err := hold("desktop", "", nil); err != nil {
		t.Fatal(err)
	}
	occupied(hold("mobile", "", nil))
	occupied(call("mobile", "takeover", connect.NewRequest(&egentv2.StartTurnRequest{SessionId: "s"}), nil))
	if err := call("desktop", "", connect.NewRequest(&egentv2.StartTurnRequest{SessionId: "s"}), func() error {
		occupied(hold("mobile", "takeover", nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("校验失败")
	if err := hold("mobile", "takeover", func() error {
		occupied(hold("desktop", "", nil))
		if control.occupancy("s", "desktop") != egentv2.Occupancy_OCCUPANCY_LOCAL {
			t.Fatal("接管校验期间不应转移持有权")
		}
		return failure
	}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	occupied(hold("mobile", "", nil))
	if err := hold("mobile", "takeover", func() error {
		control.notify("mobile", "disconnect")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	occupied(hold("mobile", "", nil))
	for _, pair := range [][2]string{{"desktop", "mobile"}, {"mobile", "desktop"}} {
		if err := hold(pair[1], "takeover", nil); err != nil {
			t.Fatal(err)
		}
		control.notify(pair[0], "heartbeat")
		control.notify(pair[0], "disconnect")
		occupied(hold(pair[0], "", nil))
		if err := hold(pair[1], "", nil); err != nil {
			t.Fatal(err)
		}
	}
}
