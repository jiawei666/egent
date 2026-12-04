package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
)

// TestOpenAIParamsRequestsReasoningSummary 验证推理摘要级别会进入请求参数。
func TestOpenAIParamsRequestsReasoningSummary(t *testing.T) {
	client := &OpenAI{
		model:            "test-model",
		reasoningSummary: "auto",
	}
	params, err := client.params(domain.LLMRequest{
		Messages: []domain.Message{
			{
				Role:  domain.RoleUser,
				Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}
	if params.Reasoning.Summary != shared.ReasoningSummaryAuto {
		t.Fatalf(
			"reasoning summary = %q, want auto",
			params.Reasoning.Summary,
		)
	}
}

// TestOpenAIParamsCanDisableReasoningSummary 验证关闭时不再发送推理摘要参数。
func TestOpenAIParamsCanDisableReasoningSummary(t *testing.T) {
	client := &OpenAI{
		model:            "test-model",
		reasoningSummary: "off",
	}
	params, err := client.params(domain.LLMRequest{
		Messages: []domain.Message{
			{
				Role:  domain.RoleUser,
				Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}
	if params.Reasoning.Summary != "" {
		t.Fatalf(
			"reasoning summary = %q, want empty",
			params.Reasoning.Summary,
		)
	}
}

// TestOpenAIParamsSendsRuntimeContextAsUserMessage 验证稳定系统指令和运行时上下文
// 分别进入 Instructions 与首个 user 输入项。
func TestOpenAIParamsSendsRuntimeContextAsUserMessage(t *testing.T) {
	client := &OpenAI{model: "test-model"}
	params, err := client.params(domain.LLMRequest{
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
	if params.Instructions.Value != "system prompt" {
		t.Fatalf("instructions = %q", params.Instructions.Value)
	}

	encoded, err := json.Marshal(params.Input.OfInputItemList)
	if err != nil {
		t.Fatalf("json.Marshal(input) error = %v", err)
	}
	var items []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(encoded, &items); err != nil {
		t.Fatalf("json.Unmarshal(input) error = %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("input item count = %d, want 2: %s", len(items), encoded)
	}
	if items[0].Role != "user" || items[0].Content != "runtime context" {
		t.Fatalf("first input item = %+v", items[0])
	}
	if items[1].Role != "user" || items[1].Content != "hello" {
		t.Fatalf("second input item = %+v", items[1])
	}
	if strings.Contains(string(encoded), "system prompt") {
		t.Fatal("system prompt leaked into Responses input items")
	}
}

// TestOpenAIParamsEnablesWebSearch 验证开启联网搜索后会追加原生 web_search 工具
// 并请求返回来源。
func TestOpenAIParamsEnablesWebSearch(t *testing.T) {
	client := &OpenAI{model: "test-model"}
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

	foundTool := false
	for _, tool := range params.Tools {
		if tool.OfWebSearch == nil {
			continue
		}
		foundTool = true
		if tool.OfWebSearch.Type != responses.WebSearchToolTypeWebSearch {
			t.Fatalf("web search tool type = %q", tool.OfWebSearch.Type)
		}
		encoded, err := json.Marshal(tool)
		if err != nil {
			t.Fatalf("json.Marshal(web_search tool) error = %v", err)
		}
		if !strings.Contains(string(encoded), `"type":"web_search"`) {
			t.Fatalf("web search tool = %s", encoded)
		}
	}
	if !foundTool {
		t.Fatal("params.Tools does not contain web_search")
	}

	foundInclude := false
	for _, include := range params.Include {
		if include == responses.ResponseIncludableWebSearchCallActionSources {
			foundInclude = true
		}
	}
	if !foundInclude {
		t.Fatal("params.Include does not request web search sources")
	}
}

// TestOpenAIOutputParsesWebSearchCall 验证 web_search_call 会归一化为领域搜索分段。
func TestOpenAIOutputParsesWebSearchCall(t *testing.T) {
	const payload = `{
		"id": "resp_1",
		"object": "response",
		"created_at": 1,
		"status": "completed",
		"model": "test-model",
		"output": [{
			"id": "ws_1",
			"type": "web_search_call",
			"status": "completed",
			"action": {
				"type": "search",
				"query": "egent web search",
				"sources": [
					{"type": "url", "url": "https://example.com/a"}
				]
			}
		}]
	}`
	var response responses.Response
	if err := json.Unmarshal([]byte(payload), &response); err != nil {
		t.Fatalf("json.Unmarshal(response) error = %v", err)
	}

	stopReason := openAIStopReason(&response)
	parts, outputStopReason, err := openAIOutput(&response, stopReason)
	if err != nil {
		t.Fatalf("openAIOutput() error = %v", err)
	}
	if outputStopReason != domain.LLMStopReasonEndTurn {
		t.Fatalf("stop reason = %q", outputStopReason)
	}

	var search *domain.WebSearchPart
	for _, part := range parts {
		if value, ok := part.(domain.WebSearchPart); ok {
			search = &value
		}
	}
	if search == nil {
		t.Fatal("web search part was not parsed")
	}
	if search.CallID != "ws_1" || search.Query != "egent web search" {
		t.Fatalf("web search part = %+v", search)
	}
	if len(search.Results) != 1 ||
		search.Results[0].URL != "https://example.com/a" {
		t.Fatalf("web search results = %+v", search.Results)
	}
	if search.Provider != "openai" {
		t.Fatalf("web search provider = %q", search.Provider)
	}
}

// TestOpenAIOutputSkipsUnparseableToolCallsWhenTruncated 验证输出截断时不会解析
// 半截工具参数，也不会把不可执行的调用交给上层。
func TestOpenAIOutputSkipsUnparseableToolCallsWhenTruncated(t *testing.T) {
	const payload = `{
		"id": "resp_truncated",
		"object": "response",
		"created_at": 1,
		"status": "incomplete",
		"model": "test-model",
		"incomplete_details": {"reason": "max_output_tokens"},
		"output": [
			{
				"id": "msg_1",
				"type": "message",
				"status": "incomplete",
				"role": "assistant",
				"content": [{
					"type": "output_text",
					"text": "partial output",
					"annotations": []
				}]
			},
			{
				"id": "fc_1",
				"type": "function_call",
				"status": "incomplete",
				"call_id": "call_1",
				"name": "write",
				"arguments": "{\"path\":\"share-flow.html\",\"content\":\"<!doctype"
			}
		]
	}`
	var response responses.Response
	if err := json.Unmarshal([]byte(payload), &response); err != nil {
		t.Fatalf("json.Unmarshal(response) error = %v", err)
	}

	stopReason := openAIStopReason(&response)
	parts, outputStopReason, err := openAIOutput(&response, stopReason)
	if err != nil {
		t.Fatalf("openAIOutput() error = %v", err)
	}
	if outputStopReason != domain.LLMStopReasonMaxTokens {
		t.Fatalf("stop reason = %q, want max_tokens", outputStopReason)
	}

	var text string
	for _, part := range parts {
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

// TestOpenAIOutputMarksInvalidToolCallsWhenComplete 验证完整响应中的非法工具
// 参数会丢弃调用、保留安全文本，并标记为可交给模型处理的输出错误。
func TestOpenAIOutputMarksInvalidToolCallsWhenComplete(t *testing.T) {
	const payload = `{
		"id": "resp_complete",
		"object": "response",
		"created_at": 1,
		"status": "completed",
		"model": "test-model",
		"output": [
			{
				"id": "msg_1",
				"type": "message",
				"status": "completed",
				"role": "assistant",
				"content": [{
					"type": "output_text",
					"text": "safe text",
					"annotations": []
				}]
			},
			{
				"id": "fc_1",
				"type": "function_call",
				"status": "completed",
				"call_id": "call_1",
				"name": "write",
				"arguments": "{"
			}
		]
	}`
	var response responses.Response
	if err := json.Unmarshal([]byte(payload), &response); err != nil {
		t.Fatalf("json.Unmarshal(response) error = %v", err)
	}

	stopReason := openAIStopReason(&response)
	parts, outputStopReason, err := openAIOutput(&response, stopReason)
	if err != nil {
		t.Fatalf("openAIOutput() error = %v", err)
	}
	if outputStopReason != domain.LLMStopReasonInvalidOutput {
		t.Fatalf("stop reason = %q, want invalid_output", outputStopReason)
	}

	var text string
	for _, part := range parts {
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

// TestOpenAIStreamUsesOutputItemsWhenFinalOutputEmpty 验证收尾事件丢失输出时，
// 会用流内累积的输出项补齐正文，而不是返回空消息。
func TestOpenAIStreamUsesOutputItemsWhenFinalOutputEmpty(t *testing.T) {
	server := newOpenAISSEServer(t,
		`{"type":"response.created","response":{"id":"resp_1","created_at":1,"model":"test-model","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"pong"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"pong","annotations":[]}]}}`,
		`{"type":"response.completed","response":{"id":"resp_1","created_at":1,"model":"test-model","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
	)

	var deltas strings.Builder
	response, err := newStreamTestClient(t, server.URL).Stream(
		context.Background(),
		retryTestRequest(),
		func(delta domain.LLMDelta) error {
			deltas.WriteString(delta.Text)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if text := textOfParts(response.Message.Parts); text != "pong" {
		t.Fatalf("message text = %q, want pong", text)
	}
	if response.StopReason != domain.LLMStopReasonEndTurn {
		t.Fatalf("stop reason = %q, want end_turn", response.StopReason)
	}
	if deltas.String() != "pong" {
		t.Fatalf("streamed deltas = %q, want pong", deltas.String())
	}
	if response.Usage.OutputTokens != 5 {
		t.Fatalf("output tokens = %d, want 5", response.Usage.OutputTokens)
	}
}

// TestOpenAIStreamKeepsToolCallsWhenFinalOutputEmpty 验证收尾事件丢失输出时，
// 流内累积的工具调用不会被丢弃。
func TestOpenAIStreamKeepsToolCallsWhenFinalOutputEmpty(t *testing.T) {
	server := newOpenAISSEServer(t,
		`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"先看工作区"}`,
		`{"type":"response.output_item.done","output_index":1,"item":{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"bash","arguments":"{\"command\":\"git status\"}"}}`,
		`{"type":"response.completed","response":{"id":"resp_2","created_at":1,"model":"test-model","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":8,"total_tokens":18}}}`,
	)

	response, err := newStreamTestClient(t, server.URL).Stream(
		context.Background(),
		retryTestRequest(),
		nil,
	)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if response.StopReason != domain.LLMStopReasonToolCalls {
		t.Fatalf("stop reason = %q, want tool_calls", response.StopReason)
	}
	calls := 0
	for _, part := range response.Message.Parts {
		call, ok := part.(domain.ToolCallPart)
		if !ok {
			continue
		}
		calls++
		if call.CallID != "call_1" || call.Name != "bash" {
			t.Fatalf("tool call = %+v", call)
		}
		if string(call.Arguments) != `{"command":"git status"}` {
			t.Fatalf("tool arguments = %s", call.Arguments)
		}
	}
	if calls != 1 {
		t.Fatalf("tool call count = %d, want 1", calls)
	}
}

// TestOpenAIStreamFallsBackToDeltasWhenOutputItemsMissing 验证连输出项都没有时，
// 用已经转发的文本增量补齐正文。
func TestOpenAIStreamFallsBackToDeltasWhenOutputItemsMissing(t *testing.T) {
	server := newOpenAISSEServer(t,
		`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"你好"}`,
		`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"！"}`,
		`{"type":"response.completed","response":{"id":"resp_3","created_at":1,"model":"test-model","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":3,"total_tokens":13}}}`,
	)

	response, err := newStreamTestClient(t, server.URL).Stream(
		context.Background(),
		retryTestRequest(),
		nil,
	)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if text := textOfParts(response.Message.Parts); text != "你好！" {
		t.Fatalf("message text = %q, want 你好！", text)
	}
}

// TestOpenAIStreamFailsOnEmptyResponse 验证既没有输出项也没有文本增量时直接报错，
// 不再静默结束轮次。
func TestOpenAIStreamFailsOnEmptyResponse(t *testing.T) {
	server := newOpenAISSEServer(t,
		`{"type":"response.completed","response":{"id":"resp_4","created_at":1,"model":"test-model","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":4,"total_tokens":14}}}`,
	)

	_, err := newStreamTestClient(t, server.URL).Stream(
		context.Background(),
		retryTestRequest(),
		nil,
	)
	if err == nil {
		t.Fatal("Stream() error = nil, want empty output error")
	}
	if !strings.Contains(err.Error(), "has no text, tool calls, or search results") {
		t.Fatalf("Stream() error = %v", err)
	}
	// 空输出是瞬时异常：本轮未输出任何增量，标记为可重试后由 Agent 重发。
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("Stream() error = %v, want retryable", err)
	}
}

// TestOpenAIStreamKeepsTruncatedEmptyResponse 验证达到 max_tokens 的空响应不算瞬时
// 空响应，仍交给 Agent 的截断处理路径。
func TestOpenAIStreamKeepsTruncatedEmptyResponse(t *testing.T) {
	server := newOpenAISSEServer(t,
		`{"type":"response.incomplete","response":{"id":"resp_6","created_at":1,"model":"test-model","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[],"usage":{"input_tokens":10,"output_tokens":0,"total_tokens":10}}}`,
	)

	response, err := newStreamTestClient(t, server.URL).Stream(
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

// TestOpenAIStreamKeepsWebSearchOnlyResponse 验证只返回搜索结果时不当作空响应报错。
func TestOpenAIStreamKeepsWebSearchOnlyResponse(t *testing.T) {
	server := newOpenAISSEServer(t,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"egent"}}}`,
		`{"type":"response.completed","response":{"id":"resp_5","created_at":1,"model":"test-model","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":6,"total_tokens":16}}}`,
	)

	response, err := newStreamTestClient(t, server.URL).Stream(
		context.Background(),
		retryTestRequest(),
		nil,
	)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	searches := 0
	for _, part := range response.Message.Parts {
		if search, ok := part.(domain.WebSearchPart); ok {
			searches++
			if search.Query != "egent" {
				t.Fatalf("search query = %q", search.Query)
			}
		}
	}
	if searches != 1 {
		t.Fatalf("search part count = %d, want 1", searches)
	}
}

// newOpenAISSEServer 创建按固定事件序列返回 Responses 流式响应的测试服务器。
func newOpenAISSEServer(t *testing.T, events ...string) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		_ *http.Request,
	) {
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.WriteHeader(http.StatusOK)
		for _, event := range events {
			if _, err := io.WriteString(writer, "data: "+event+"\n\n"); err != nil {
				t.Errorf("write stream event: %v", err)
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// newStreamTestClient 创建指向测试服务器的 OpenAI 客户端。
func newStreamTestClient(t *testing.T, baseURL string) *OpenAI {
	t.Helper()

	restoreLLMConfig(t, config.ProviderOpenAI, baseURL)
	client, err := NewOpenAI()
	if err != nil {
		t.Fatalf("NewOpenAI() error = %v", err)
	}
	client.location = time.UTC
	return client
}

// textOfParts 拼接消息分段里的正文。
func textOfParts(parts []domain.ContentPart) string {
	var text strings.Builder
	for _, part := range parts {
		if value, ok := part.(domain.TextPart); ok {
			text.WriteString(value.Text)
		}
	}
	return text.String()
}
