package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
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

	parts, outputStopReason, err := anthropicOutput(
		message.Content,
		domain.LLMStopReasonEndTurn,
	)
	if err != nil {
		t.Fatalf("anthropicOutput() error = %v", err)
	}
	if outputStopReason != domain.LLMStopReasonEndTurn {
		t.Fatalf("stop reason = %q, want end_turn", outputStopReason)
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

// TestAnthropicOutputSkipsToolUseWhenTruncated 验证输出截断时不保留工具调用。
func TestAnthropicOutputSkipsToolUseWhenTruncated(t *testing.T) {
	const payload = `{
		"id": "msg_truncated",
		"type": "message",
		"role": "assistant",
		"model": "test-model",
		"stop_reason": "max_tokens",
		"content": [
			{"type": "text", "text": "partial output"},
			{
				"type": "tool_use",
				"id": "toolu_1",
				"name": "write",
				"input": {"path": "share-flow.html"}
			}
		],
		"usage": {"input_tokens": 1, "output_tokens": 2}
	}`
	var message anthropic.Message
	if err := json.Unmarshal([]byte(payload), &message); err != nil {
		t.Fatalf("json.Unmarshal(message) error = %v", err)
	}

	response, err := anthropicDomainResponse(&message, time.UTC)
	if err != nil {
		t.Fatalf("anthropicDomainResponse() error = %v", err)
	}
	if response.StopReason != domain.LLMStopReasonMaxTokens {
		t.Fatalf("stop reason = %q, want max_tokens", response.StopReason)
	}

	var text string
	for _, part := range response.Message.Parts {
		switch value := part.(type) {
		case domain.TextPart:
			text += value.Text
		case domain.ToolCallPart:
			t.Fatalf("truncated tool call was preserved: %+v", value)
		}
	}
	if text != "partial output" {
		t.Fatalf("text = %q, want partial output", text)
	}
}

// TestAnthropicOutputMarksInvalidToolUseWhenComplete 验证完整响应中的非法工具
// 参数会丢弃调用、保留安全文本，并标记为可交给模型处理的输出错误。
func TestAnthropicOutputMarksInvalidToolUseWhenComplete(t *testing.T) {
	const payload = `{
		"id": "msg_invalid",
		"type": "message",
		"role": "assistant",
		"model": "test-model",
		"stop_reason": "tool_use",
		"content": [
			{"type": "text", "text": "safe text"},
			{
				"type": "tool_use",
				"id": "toolu_bad",
				"name": "write",
				"input": "not an object"
			}
		],
		"usage": {"input_tokens": 1, "output_tokens": 2}
	}`
	var message anthropic.Message
	if err := json.Unmarshal([]byte(payload), &message); err != nil {
		t.Fatalf("json.Unmarshal(message) error = %v", err)
	}

	response, err := anthropicDomainResponse(&message, time.UTC)
	if err != nil {
		t.Fatalf("anthropicDomainResponse() error = %v", err)
	}
	if response.StopReason != domain.LLMStopReasonInvalidOutput {
		t.Fatalf(
			"stop reason = %q, want invalid_output",
			response.StopReason,
		)
	}

	var text string
	for _, part := range response.Message.Parts {
		switch value := part.(type) {
		case domain.TextPart:
			text += value.Text
		case domain.ToolCallPart:
			t.Fatalf("invalid tool call was preserved: %+v", value)
		}
	}
	if text != "safe text" {
		t.Fatalf("text = %q, want safe text", text)
	}
}

// TestAnthropicParamsMarksCacheBreakpoints 验证缓存断点落在工具、系统指令和
// 消息三段末尾。
//
// Anthropic 的缓存前缀按「工具定义 → 系统指令 → 消息」累积，断点必须标记在
// 各段最后一个内容块上，且只能落在末尾，否则会缓存尚未稳定的内容。
func TestAnthropicParamsMarksCacheBreakpoints(t *testing.T) {
	client := &Anthropic{model: "test-model"}
	readSchema := json.RawMessage(`{"type":"object"}`)
	params, err := client.params(domain.LLMRequest{
		InitialInstruction: "system prompt",
		RuntimeContext:     "runtime context",
		Tools: []domain.ToolDefinition{
			{Name: "grep", Description: "search", InputSchema: readSchema},
			{Name: "read", Description: "read", InputSchema: readSchema},
		},
		Messages: []domain.Message{
			{
				Role:  domain.RoleUser,
				Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
			},
			{
				Role: domain.RoleAssistant,
				Parts: []domain.ContentPart{
					domain.ToolCallPart{
						CallID:    "call-1",
						Name:      "read",
						Arguments: json.RawMessage(`{"path":"a.txt"}`),
					},
				},
			},
			{
				Role: domain.RoleTool,
				Parts: []domain.ContentPart{
					domain.ToolResultPart{CallID: "call-1", Content: "content"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}

	if len(params.Tools) != 2 {
		t.Fatalf("tool count = %d, want 2", len(params.Tools))
	}
	if hasCacheBreakpoint(params.Tools[0].OfTool.CacheControl) {
		t.Fatal("first tool must not carry a cache breakpoint")
	}
	if !hasCacheBreakpoint(params.Tools[1].OfTool.CacheControl) {
		t.Fatal("last tool must carry a cache breakpoint")
	}
	if len(params.System) != 1 || !hasCacheBreakpoint(params.System[0].CacheControl) {
		t.Fatalf("system blocks = %+v, want cache breakpoint on last block",
			params.System)
	}

	last := params.Messages[len(params.Messages)-1]
	lastBlock := last.Content[len(last.Content)-1]
	control := lastBlock.GetCacheControl()
	if control == nil || !hasCacheBreakpoint(*control) {
		t.Fatalf("last message block = %+v, want cache breakpoint", lastBlock)
	}
	encoded, err := json.Marshal(lastBlock)
	if err != nil {
		t.Fatalf("json.Marshal(lastBlock) error = %v", err)
	}
	if !strings.Contains(string(encoded), `"cache_control":{"type":"ephemeral"}`) {
		t.Fatalf("encoded last block = %s, want cache_control", encoded)
	}
	first := params.Messages[0]
	if control := first.Content[0].GetCacheControl(); control != nil &&
		hasCacheBreakpoint(*control) {
		t.Fatal("earlier message blocks must not carry cache breakpoints")
	}
	firstEncoded, err := json.Marshal(first.Content[0])
	if err != nil {
		t.Fatalf("json.Marshal(first block) error = %v", err)
	}
	if strings.Contains(string(firstEncoded), "cache_control") {
		t.Fatalf("encoded first block = %s, want no cache_control", firstEncoded)
	}
}

// TestAnthropicParamsMarksWebSearchCacheBreakpoint 验证联网搜索作为最后一个
// 工具时，缓存断点落在该原生工具上。
func TestAnthropicParamsMarksWebSearchCacheBreakpoint(t *testing.T) {
	client := &Anthropic{model: "test-model"}
	params, err := client.params(domain.LLMRequest{
		InitialInstruction: "system prompt",
		Messages: []domain.Message{{
			Role:  domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
		}},
		WebSearch: true,
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}

	last := params.Tools[len(params.Tools)-1]
	if last.OfWebSearchTool20250305 == nil {
		t.Fatalf("last tool = %+v, want web search", last)
	}
	if !hasCacheBreakpoint(last.OfWebSearchTool20250305.CacheControl) {
		t.Fatal("web search tool must carry a cache breakpoint")
	}
}

// hasCacheBreakpoint 报告缓存断点参数是否已设置。
func hasCacheBreakpoint(control anthropic.CacheControlEphemeralParam) bool {
	return control.Type != ""
}

// anthropicTestEvent 描述一条测试用 SSE 事件。
type anthropicTestEvent struct {
	// name 是 SSE 的 event 名，对应消息流的原始事件类型。
	name string
	// data 是事件的 JSON 载荷。
	data string
}

// newAnthropicSSEServer 创建按固定事件序列返回 Messages 流式响应的测试服务器。
func newAnthropicSSEServer(t *testing.T, events ...anthropicTestEvent) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, event := range events {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.name, event.data)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// newAnthropicStreamClient 创建指向测试服务器的 Anthropic 客户端。
func newAnthropicStreamClient(t *testing.T, baseURL string) *Anthropic {
	t.Helper()
	client := anthropic.NewClient(
		option.WithAPIKey("test-key"),
		option.WithMaxRetries(0),
		option.WithBaseURL(baseURL),
	)
	return &Anthropic{client: &client, model: "test-model", location: time.UTC}
}

// anthropicEmptyMessageStart 是没有任何内容块的消息开始事件。
const anthropicEmptyMessageStart = `{"type":"message_start","message":{"id":"msg_empty","type":"message","role":"assistant","model":"test-model","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":0}}}`

// TestAnthropicStreamRetriesEmptyResponse 验证 message_stop 后仍无内容时按瞬时空响应
// 处理，并标记为可重试，让 Agent 重发而不是结束整轮。
func TestAnthropicStreamRetriesEmptyResponse(t *testing.T) {
	server := newAnthropicSSEServer(t,
		anthropicTestEvent{name: "message_start", data: anthropicEmptyMessageStart},
		anthropicTestEvent{name: "message_stop", data: `{"type":"message_stop"}`},
	)

	_, err := newAnthropicStreamClient(t, server.URL).Stream(
		context.Background(),
		retryTestRequest(),
		nil,
	)
	if err == nil {
		t.Fatal("Stream() error = nil, want empty response error")
	}
	if !strings.Contains(err.Error(), "has no text, tool calls, or search results") {
		t.Fatalf("Stream() error = %v", err)
	}
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("Stream() error = %v, want retryable", err)
	}
}

// TestAnthropicStreamKeepsTruncatedEmptyResponse 验证达到 max_tokens 的空响应不算
// 瞬时空响应，仍交给 Agent 的截断处理路径。
func TestAnthropicStreamKeepsTruncatedEmptyResponse(t *testing.T) {
	server := newAnthropicSSEServer(t,
		anthropicTestEvent{name: "message_start", data: anthropicEmptyMessageStart},
		anthropicTestEvent{
			name: "message_delta",
			data: `{"type":"message_delta","delta":{"stop_reason":"max_tokens","stop_sequence":null},"usage":{"output_tokens":1}}`,
		},
		anthropicTestEvent{name: "message_stop", data: `{"type":"message_stop"}`},
	)

	response, err := newAnthropicStreamClient(t, server.URL).Stream(
		context.Background(),
		retryTestRequest(),
		nil,
	)
	if err != nil {
		t.Fatalf("Stream() error = %v, want truncated response", err)
	}
	if response.StopReason != domain.LLMStopReasonMaxTokens {
		t.Fatalf("stop reason = %q, want max_tokens", response.StopReason)
	}
}

// TestAnthropicUsageCountsCachedInput 验证缓存命中的输入仍算进上下文占用。
//
// Anthropic 的 input_tokens 只报未命中缓存的增量，命中前缀在
// cache_read_input_tokens 里；只看 input_tokens 会让一次 15 万 token 的请求
// 显示成 700 个 token，底部占用一直是 0%，压缩预算也校不准。
func TestAnthropicUsageCountsCachedInput(t *testing.T) {
	response := &anthropic.Message{
		ID: "msg_cached",
		Usage: anthropic.Usage{
			InputTokens:              712,
			CacheReadInputTokens:     151_552,
			CacheCreationInputTokens: 1_200,
			OutputTokens:             747,
		},
	}

	got, err := anthropicDomainResponse(response, time.UTC)
	if err != nil {
		t.Fatalf("anthropicDomainResponse() error = %v", err)
	}
	if got.Usage.InputTokens != 153_464 {
		t.Fatalf("input tokens = %d, want 153464 (uncached + cache read + cache write)", got.Usage.InputTokens)
	}
	if got.Usage.CachedInputTokens != 151_552 {
		t.Fatalf("cached input tokens = %d, want 151552", got.Usage.CachedInputTokens)
	}
	if got.Usage.TotalTokens != 154_211 {
		t.Fatalf("total tokens = %d, want 154211", got.Usage.TotalTokens)
	}
}
