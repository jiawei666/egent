package server

import (
	"testing"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// Test工具调用参数随事件与历史送达 挡住协议翻译丢掉 arguments_json 的退化：
// 丢掉之后客户端只能显示工具名，看不到实际执行的命令与路径。
func Test工具调用参数随事件与历史送达(t *testing.T) {
	arguments := `{"path":"README.md","offset":40}`
	call := convmessage.ToolCallPart{
		CallID:    "call-1",
		Name:      "read",
		Arguments: []byte(arguments),
	}

	event := sessionEvent(agentturn.SessionEvent{
		SessionID: "session-1",
		Event: agentturn.TurnEvent{
			Type:     agentturn.EventToolStarted,
			TurnID:   "turn-1",
			ToolCall: &call,
		},
	})
	started := event.GetToolStarted()
	if started == nil {
		t.Fatalf("事件没有携带工具调用：%v", event)
	}
	if started.GetName() != "read" {
		t.Errorf("工具名 = %q，期望 %q", started.GetName(), "read")
	}
	if started.GetArgumentsJson() != arguments {
		t.Errorf("事件参数 = %q，期望 %q", started.GetArgumentsJson(), arguments)
	}

	message := messageValue(convmessage.Message{
		ID:       "message-1",
		Role:     convmessage.RoleAssistant,
		Parts:    []convmessage.ContentPart{call},
		Sequence: 1,
	})
	if len(message.GetParts()) != 1 {
		t.Fatalf("历史消息分段数 = %d，期望 1", len(message.GetParts()))
	}
	historyCall := message.GetParts()[0].GetToolCall()
	if historyCall == nil {
		t.Fatalf("历史消息没有携带工具调用：%v", message)
	}
	if historyCall.GetArgumentsJson() != arguments {
		t.Errorf("历史参数 = %q，期望 %q", historyCall.GetArgumentsJson(), arguments)
	}
}
