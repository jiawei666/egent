package tui

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	tea "github.com/charmbracelet/bubbletea"

	rpc "github.com/jiawei666/egent/entry/client"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// Test会话占用时显式接管 验证普通持有、写入拒绝和主动接管使用同一协议。
func Test会话占用时显式接管(t *testing.T) {
	failure := connect.NewError(connect.CodeFailedPrecondition, errors.New("occupied"))
	detail, err := connect.NewErrorDetail(&egentv2.Failure{Reason: egentv2.Reason_REASON_SESSION_OCCUPIED})
	if err != nil {
		t.Fatal(err)
	}
	failure.AddDetail(detail)
	server := httptest.NewServer(connect.NewUnaryHandler(egentv2connect.SessionServiceHoldSessionProcedure,
		func(_ context.Context, req *connect.Request[egentv2.HoldSessionRequest]) (*connect.Response[egentv2.HoldSessionResponse], error) {
			if req.Header().Get("Egent-Session-Control") != "takeover" {
				return nil, failure
			}
			return connect.NewResponse(&egentv2.HoldSessionResponse{}), nil
		}))
	defer server.Close()
	client := rpc.New(server.Client(), server.URL)
	defer client.Disconnect()
	m := skillsTestModel(client, t.TempDir())
	m.sessionID = "s"
	runCommands(t, m, m.holdSessionCommand("s"))
	if !m.inputLocked() {
		t.Fatal("打开会话不能自动接管")
	}
	command, handled := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
	if !handled || command == nil {
		t.Fatal("未处理接管按键")
	}
	runCommands(t, m, command)
	if m.inputLocked() {
		t.Fatal("接管后应恢复输入")
	}
	m.handleTurnStarted(turnStartedMessage{err: failure})
	if !m.inputLocked() || m.running || m.starting {
		t.Fatal("其他客户端接管后，写入被拒应停止启动并锁住输入框")
	}
	m.handleSessionHold(sessionHoldMessage{sessionID: "other", takeover: true})
	if !m.inputLocked() {
		t.Fatal("旧会话的接管结果不能影响当前会话")
	}
}
