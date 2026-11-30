package observability

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestNewRequestTraceViewUsesChatMLForPlayground 验证模型请求会被转换成
// Langfuse Playground 可导入的 ChatML 消息、工具调用和工具结果。
func TestNewRequestTraceViewUsesChatMLForPlayground(t *testing.T) {
	request := domain.LLMRequest{
		Model:              "workbuddy/deepseek-v4.1-flash",
		InitialInstruction: "You are a coding agent.",
		Messages: []domain.Message{
			{
				Role: domain.RoleUser,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: "你好"},
				},
			},
			{
				Role: domain.RoleAssistant,
				Parts: []domain.ContentPart{
					domain.ReasoningPart{Content: "先读取文件"},
					domain.TextPart{Text: "我来看看。"},
					domain.ToolCallPart{
						CallID:    "call-read",
						Name:      "read",
						Arguments: json.RawMessage(`{"path":"README.md"}`),
					},
					domain.ToolCallPart{
						CallID:    "call-find",
						Name:      "find",
						Arguments: json.RawMessage(`{"pattern":"*.go"}`),
					},
				},
			},
			{
				Role: domain.RoleTool,
				Parts: []domain.ContentPart{
					domain.ToolResultPart{
						CallID:  "call-read",
						Content: "read result",
					},
					domain.ToolResultPart{
						CallID:  "call-find",
						Content: "find result",
					},
				},
			},
		},
		Tools: []domain.ToolDefinition{{
			Name:        "read",
			Description: "Read a file.",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
		MaxTokens: 2048,
	}

	view := newRequestTraceView(request)
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if _, exists := raw["system"]; exists {
		t.Fatal("request view still contains a top-level system field")
	}

	var decoded requestTraceView
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(requestTraceView) error = %v", err)
	}
	if len(decoded.Messages) != 5 {
		t.Fatalf("message count = %d, want 5", len(decoded.Messages))
	}
	requireTextMessage(t, decoded.Messages[0], domain.RoleSystem, "You are a coding agent.")
	requireTextMessage(t, decoded.Messages[1], domain.RoleUser, "你好")

	assistant := decoded.Messages[2]
	requireTextMessage(t, assistant, domain.RoleAssistant, "我来看看。")
	if len(assistant.Thinking) != 1 || assistant.Thinking[0].Content != "先读取文件" {
		t.Fatalf("assistant thinking = %+v, want reasoning content", assistant.Thinking)
	}
	if len(assistant.ToolCalls) != 2 {
		t.Fatalf("assistant tool calls = %d, want 2", len(assistant.ToolCalls))
	}
	if assistant.ToolCalls[0].ID != "call-read" ||
		assistant.ToolCalls[0].Name != "read" ||
		assistant.ToolCalls[0].Arguments != `{"path":"README.md"}` {
		t.Fatalf("first tool call = %+v", assistant.ToolCalls[0])
	}

	requireToolResultMessage(t, decoded.Messages[3], "call-read", "read result")
	requireToolResultMessage(t, decoded.Messages[4], "call-find", "find result")
	if len(decoded.Tools) != 1 || decoded.Tools[0].Parameters == nil {
		t.Fatalf("tool definitions = %+v, want parameters", decoded.Tools)
	}
	if strings.Contains(string(encoded), `"parts"`) {
		t.Fatalf("request view still contains legacy parts: %s", encoded)
	}
	if strings.Contains(string(encoded), `"input_schema"`) {
		t.Fatalf("request view still contains legacy input_schema: %s", encoded)
	}
}

// TestNewRequestTraceViewSeparatesSystemAndRuntimeContext 验证 trace 视图按实际
// 请求顺序区分 system 指令和 user 运行时上下文。
func TestNewRequestTraceViewSeparatesSystemAndRuntimeContext(t *testing.T) {
	view := newRequestTraceView(domain.LLMRequest{
		InitialInstruction: "system prompt",
		RuntimeContext:     "runtime context",
		Messages: []domain.Message{{
			Role:  domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
		}},
	})
	if len(view.Messages) != 3 {
		t.Fatalf("message count = %d, want 3", len(view.Messages))
	}
	requireTextMessage(t, view.Messages[0], domain.RoleSystem, "system prompt")
	requireTextMessage(t, view.Messages[1], domain.RoleUser, "runtime context")
	requireTextMessage(t, view.Messages[2], domain.RoleUser, "hello")
}

// requireTextMessage 验证一条普通文本消息。
func requireTextMessage(
	t *testing.T,
	message messageTraceView,
	role domain.Role,
	content string,
) {
	t.Helper()
	if message.Role != role || message.Content != content {
		t.Fatalf(
			"message = {role:%q content:%q}, want {role:%q content:%q}",
			message.Role,
			message.Content,
			role,
			content,
		)
	}
}

// requireToolResultMessage 验证一条 ChatML 工具结果消息。
func requireToolResultMessage(
	t *testing.T,
	message messageTraceView,
	callID string,
	content string,
) {
	t.Helper()
	if message.Role != domain.RoleTool ||
		message.ToolCallID != callID ||
		message.Content != content {
		t.Fatalf(
			"tool message = {role:%q call_id:%q content:%q}, want {role:%q call_id:%q content:%q}",
			message.Role,
			message.ToolCallID,
			message.Content,
			domain.RoleTool,
			callID,
			content,
		)
	}
}
