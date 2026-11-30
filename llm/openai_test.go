package llm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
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
