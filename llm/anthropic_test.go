package llm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/jiawei666/egent/domain"
)

// TestAnthropicParamsSendsRuntimeContextAsUserMessage 验证系统指令进入顶层 System，
// 运行时上下文进入首个 user 消息。
func TestAnthropicParamsSendsRuntimeContextAsUserMessage(t *testing.T) {
	client := &Anthropic{model: "test-model"}
	params, err := client.params(domain.LLMRequest{
		Model:              "test-model",
		InitialInstruction: "system prompt",
		RuntimeContext:     "runtime context",
		Messages: []domain.Message{{
			Role:  domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
		}},
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}
	if len(params.System) != 1 || params.System[0].Text != "system prompt" {
		t.Fatalf("system blocks = %+v", params.System)
	}
	if len(params.Messages) != 1 {
		t.Fatalf("message count = %d, want merged user message", len(params.Messages))
	}
	if params.Messages[0].Role != anthropic.MessageParamRoleUser {
		t.Fatalf("first message role = %q", params.Messages[0].Role)
	}

	encoded, err := json.Marshal(params.Messages[0].Content)
	if err != nil {
		t.Fatalf("json.Marshal(messages[0].content) error = %v", err)
	}
	if !strings.Contains(string(encoded), "runtime context") ||
		!strings.Contains(string(encoded), "hello") {
		t.Fatalf("user content = %s", encoded)
	}
	if strings.Contains(string(encoded), "system prompt") {
		t.Fatal("system prompt leaked into Anthropic messages")
	}
}
