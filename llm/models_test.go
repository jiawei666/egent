package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jiawei666/egent/config"
)

// TestOpenAIListModelsFiltersNonChat 验证列表保持顺序并过滤非对话模型与重复项。
func TestOpenAIListModelsFiltersNonChat(t *testing.T) {
	server := newModelListServer(t, `{
		"object": "list",
		"data": [
			{"id": "text-embedding-3-small", "object": "model"},
			{"id": "gpt-5-codex", "object": "model"},
			{"id": "tts-1", "object": "model"},
			{"id": "gpt-5-codex", "object": "model"},
			{"id": "whisper-1", "object": "model"},
			{"id": "gpt-5-mini", "object": "model"},
			{"id": " ", "object": "model"}
		]
	}`)
	restoreLLMConfig(t, config.ProviderOpenAI, server.URL)

	client, err := NewOpenAI()
	if err != nil {
		t.Fatalf("NewOpenAI() error = %v", err)
	}
	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels() error = %v", err)
	}
	want := []string{"gpt-5-codex", "gpt-5-mini"}
	if strings.Join(models, ",") != strings.Join(want, ",") {
		t.Fatalf("models = %v, want %v", models, want)
	}
}

// TestAnthropicListModelsSkipsRetired 验证已退休模型不进入候选列表。
func TestAnthropicListModelsSkipsRetired(t *testing.T) {
	server := newModelListServer(t, `{
		"data": [
			{"id": "claude-opus-4-6", "type": "model", "lifecycle": "active"},
			{"id": "claude-sonnet-3-7", "type": "model", "lifecycle": "retired"},
			{"id": "claude-haiku-4-5", "type": "model", "lifecycle": "deprecated"}
		],
		"has_more": false,
		"first_id": "claude-opus-4-6",
		"last_id": "claude-haiku-4-5"
	}`)
	restoreLLMConfig(t, config.ProviderAnthropic, server.URL)

	client, err := NewAnthropic()
	if err != nil {
		t.Fatalf("NewAnthropic() error = %v", err)
	}
	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels() error = %v", err)
	}
	want := []string{"claude-opus-4-6", "claude-haiku-4-5"}
	if strings.Join(models, ",") != strings.Join(want, ",") {
		t.Fatalf("models = %v, want %v", models, want)
	}
}

// TestListModelsReportsProviderError 验证列表请求失败时返回错误而不是空列表。
func TestListModelsReportsProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		_ *http.Request,
	) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusUnauthorized)
		if _, err := io.WriteString(writer, `{"error":{"message":"denied"}}`); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	restoreLLMConfig(t, config.ProviderOpenAI, server.URL)

	if _, err := ListModels(context.Background()); err == nil {
		t.Fatal("ListModels() error = nil, want a provider error")
	}
}

// TestIsChatModel 验证非对话模型的名称判定。
func TestIsChatModel(t *testing.T) {
	cases := map[string]bool{
		"gpt-5-codex":                  true,
		"claude-sonnet-4-5":            true,
		"text-embedding-3-large":       false,
		"gpt-image-1":                  false,
		"gpt-4o-mini-tts":              false,
		"omni-moderation-latest":       false,
		"whisper-1":                    false,
		"gpt-4o-realtime-preview":      false,
		"computer-use-preview":         false,
		"deepseek/deepseek-v4.1-flash": true,
	}
	for id, want := range cases {
		if got := isChatModel(id); got != want {
			t.Fatalf("isChatModel(%q) = %v, want %v", id, got, want)
		}
	}
}

// newModelListServer 创建固定返回给定 JSON 的测试服务器，忽略请求路径。
func newModelListServer(t *testing.T, body string) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		_ *http.Request,
	) {
		writer.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(writer, body); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// TestModelContextWindowsReadsGatewayFields 验证网关上报的窗口字段被读取，
// 并按 context_window > context_length > max_input_tokens 的优先级取值。
func TestModelContextWindowsReadsGatewayFields(t *testing.T) {
	server := newModelListServer(t, `{
		"object": "list",
		"data": [
			{"id": "auto/gpt-6-luna", "context_window": 1000000, "context_length": 900000},
			{"id": "legacy-model", "context_length": 256000},
			{"id": "input-only", "max_input_tokens": 120000, "max_output_tokens": 8000},
			{"id": "no-window"}
		]
	}`)
	restoreLLMConfig(t, config.ProviderOpenAI, server.URL)
	config.Default.LLM.MaxTokens = 4000

	windows, err := ModelContextWindows(context.Background())
	if err != nil {
		t.Fatalf("ModelContextWindows() error = %v", err)
	}
	cases := map[string]int{
		"auto/gpt-6-luna": 1000000,
		"legacy-model":    256000,
		"input-only":      128000,
	}
	for model, want := range cases {
		if got := windows[model]; got != want {
			t.Fatalf("window for %q = %d, want %d", model, got, want)
		}
	}
	if _, ok := windows["no-window"]; ok {
		t.Fatal("model without window fields should be skipped")
	}
}

// TestModelContextWindowsSkipsOfficialEndpoint 验证没有自定义地址时不请求列表。
func TestModelContextWindowsSkipsOfficialEndpoint(t *testing.T) {
	restoreLLMConfig(t, config.ProviderOpenAI, "")

	windows, err := ModelContextWindows(context.Background())
	if err != nil {
		t.Fatalf("ModelContextWindows() error = %v", err)
	}
	if windows != nil {
		t.Fatalf("windows = %v, want nil", windows)
	}
}
