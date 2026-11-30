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

// TestAnthropicParamsEnablesWebSearch 验证开启联网搜索后追加原生 web_search
// server tool。
func TestAnthropicParamsEnablesWebSearch(t *testing.T) {
	client := &Anthropic{model: "test-model"}
	params, err := client.params(domain.LLMRequest{
		Messages: []domain.Message{{
			Role:  domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
		}},
		WebSearch: true,
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}

	found := false
	for _, tool := range params.Tools {
		if tool.OfWebSearchTool20250305 == nil {
			continue
		}
		found = true
		encoded, err := json.Marshal(tool.OfWebSearchTool20250305)
		if err != nil {
			t.Fatalf("json.Marshal(web_search tool) error = %v", err)
		}
		if !strings.Contains(string(encoded), `"name":"web_search"`) ||
			!strings.Contains(string(encoded), `"type":"web_search_20250305"`) {
			t.Fatalf("web search tool = %s", encoded)
		}
	}
	if !found {
		t.Fatal("params.Tools does not contain web search server tool")
	}
}

// TestAnthropicOutputMergesWebSearchBlocks 验证 server_tool_use 与结果块合并为
// 一个联网搜索分段。
func TestAnthropicOutputMergesWebSearchBlocks(t *testing.T) {
	const payload = `{
		"id": "msg_1",
		"type": "message",
		"role": "assistant",
		"model": "test-model",
		"stop_reason": "end_turn",
		"content": [
			{
				"type": "server_tool_use",
				"id": "srvtoolu_1",
				"name": "web_search",
				"input": {"query": "egent web search"}
			},
			{
				"type": "web_search_tool_result",
				"tool_use_id": "srvtoolu_1",
				"content": [{
					"type": "web_search_result",
					"url": "https://example.com/a",
					"title": "Example",
					"page_age": "2026-01-01",
					"encrypted_content": "x"
				}]
			},
			{"type": "text", "text": "answer"}
		],
		"usage": {"input_tokens": 1, "output_tokens": 2}
	}`
	var message anthropic.Message
	if err := json.Unmarshal([]byte(payload), &message); err != nil {
		t.Fatalf("json.Unmarshal(message) error = %v", err)
	}

	parts, err := anthropicOutput(message.Content)
	if err != nil {
		t.Fatalf("anthropicOutput() error = %v", err)
	}

	var search *domain.WebSearchPart
	var text string
	for _, part := range parts {
		switch value := part.(type) {
		case domain.WebSearchPart:
			search = &value
		case domain.TextPart:
			text += value.Text
		}
	}
	if search == nil {
		t.Fatal("web search part was not parsed")
	}
	if search.CallID != "srvtoolu_1" || search.Query != "egent web search" {
		t.Fatalf("web search part = %+v", search)
	}
	if len(search.Results) != 1 ||
		search.Results[0].URL != "https://example.com/a" ||
		search.Results[0].Title != "Example" {
		t.Fatalf("web search results = %+v", search.Results)
	}
	if text != "answer" {
		t.Fatalf("text = %q", text)
	}
}
