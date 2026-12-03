package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// repeatCall 构造一次指定参数的工具调用。
func repeatCall(name string, arguments string) domain.ToolCallPart {
	return domain.ToolCallPart{
		CallID:    "call-" + name,
		Name:      name,
		Arguments: json.RawMessage(arguments),
	}
}

// TestRepeatGuardFiresAtThresholds 验证只在 3、5、8 次连续重复时提醒。
func TestRepeatToolGuardFiresAtThresholds(t *testing.T) {
	t.Parallel()

	guard := repeatToolGuard{}
	call := repeatCall("read", `{"path":"a.go"}`)
	for count := 1; count <= repeatDetailThreshold; count++ {
		notice := guard.observe(call, domain.ToolResult{Content: "same"})
		want := count == repeatGentleThreshold || count == repeatDetailThreshold
		if want && notice == "" {
			t.Fatalf("count %d: notice = empty, want reminder", count)
		}
		if !want && notice != "" {
			t.Fatalf("count %d: notice = %q, want empty", count, notice)
		}
		if count == repeatGentleThreshold &&
			!strings.Contains(notice, "identical arguments 3 times") {
			t.Fatalf("gentle notice = %q", notice)
		}
		if count == repeatDetailThreshold {
			for _, fragment := range []string{
				"tool: read",
				"consecutive_calls: 6",
				`"path":"a.go"`,
			} {
				if !strings.Contains(notice, fragment) {
					t.Fatalf("detail notice = %q, want fragment %q", notice, fragment)
				}
			}
		}
	}
}

// TestRepeatGuardResetsOnDifferentCall 验证不同参数或不同工具会重置重复链。
func TestRepeatToolGuardResetsOnDifferentCall(t *testing.T) {
	t.Parallel()

	guard := repeatToolGuard{}
	first := repeatCall("read", `{"path":"a.go"}`)
	second := repeatCall("read", `{"path":"b.go"}`)
	guard.observe(first, domain.ToolResult{})
	guard.observe(first, domain.ToolResult{})
	if notice := guard.observe(second, domain.ToolResult{}); notice != "" {
		t.Fatalf("notice after switching arguments = %q, want empty", notice)
	}
	guard.observe(second, domain.ToolResult{})
	if notice := guard.observe(first, domain.ToolResult{}); notice != "" {
		t.Fatalf("notice after switching back = %q, want empty", notice)
	}
}

// TestRepeatGuardIgnoresArgumentOrder 验证参数键顺序不同仍算同一次调用。
func TestRepeatToolGuardIgnoresArgumentOrder(t *testing.T) {
	t.Parallel()

	guard := repeatToolGuard{}
	guard.observe(repeatCall("grep", `{"pattern":"a","path":"b"}`), domain.ToolResult{})
	guard.observe(repeatCall("grep", `{"path":"b","pattern":"a"}`), domain.ToolResult{})
	notice := guard.observe(
		repeatCall("grep", `{"pattern":"a","path":"b"}`),
		domain.ToolResult{},
	)
	if !strings.Contains(notice, "identical arguments 3 times") {
		t.Fatalf("notice = %q, want gentle reminder", notice)
	}
}

// TestRepeatGuardRestartsAfterSendMessage 验证成功等待消息会重置计数，失败不会。
func TestRepeatToolGuardRestartsAfterSendMessage(t *testing.T) {
	t.Parallel()

	call := repeatCall("send_message", `{"target":"parent"}`)

	failed := domain.ToolResult{Content: "target not found", IsError: true}
	guard := repeatToolGuard{}
	guard.observe(call, failed)
	guard.observe(call, failed)
	if notice := guard.observe(call, failed); notice == "" {
		t.Fatal("failed send_message should count as a repeat")
	}

	guard = repeatToolGuard{}
	guard.observe(call, domain.ToolResult{Content: "delivered"})
	guard.observe(call, domain.ToolResult{Content: "delivered"})
	if notice := guard.observe(call, domain.ToolResult{Content: "delivered"}); notice != "" {
		t.Fatalf("successful send_message notice = %q, want empty", notice)
	}
}

// TestRepeatGuardResetClearsChain 验证清空后重新计数。
func TestRepeatToolGuardResetClearsChain(t *testing.T) {
	t.Parallel()

	guard := repeatToolGuard{}
	call := repeatCall("read", `{"path":"a.go"}`)
	guard.observe(call, domain.ToolResult{})
	guard.observe(call, domain.ToolResult{})
	guard.reset()
	if notice := guard.observe(call, domain.ToolResult{}); notice != "" {
		t.Fatalf("notice after reset = %q, want empty", notice)
	}
}

// TestReActTurnInjectsRepeatNotice 验证重复调用提醒在真实轮次中注入并持久化。
func TestReActTurnInjectsRepeatNotice(t *testing.T) {
	t.Parallel()

	var (
		// step 是当前模型调用序号。
		step int
		// repeatNotices 记录注入的重复调用提醒。
		repeatNotices []string
	)
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			step++
			if step == 7 {
				return textResponse("stopped after the hard limit"), nil
			}
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   fmt.Sprintf("assistant-%d", step),
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						repeatCall("echo", `{"value":"same"}`),
					},
				},
				StopReason: domain.LLMStopReasonToolCalls,
			}, nil
		},
	}
	tools, err := domain.NewToolRegistry(echoTool{})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	messages := &captureMessageStore{}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:              model,
		ContextManager:     newTestContextManager(t),
		Tools:              tools,
		MessageRepository:  messages,
		StepBudgetWarnings: []int{7},
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-repeat",
		Messages: []domain.Message{userMessage("keep going")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	for _, message := range messages.messages {
		if message.Source.Kind != domain.MessageSourceAgent {
			continue
		}
		text := messageText(message)
		if strings.Contains(text, "identical arguments") ||
			strings.Contains(text, "repeated identical tool call") {
			repeatNotices = append(repeatNotices, text)
		}
	}
	if len(repeatNotices) != 2 {
		t.Fatalf("repeat notices = %d, want 2", len(repeatNotices))
	}
	if !strings.Contains(repeatNotices[0], "identical arguments 3 times") {
		t.Fatalf("first repeat notice = %q", repeatNotices[0])
	}
	if !strings.Contains(repeatNotices[1], "consecutive_calls: 6") {
		t.Fatalf("second repeat notice = %q", repeatNotices[1])
	}
}
