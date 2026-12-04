package config

import "testing"

// TestLoadLLMBuiltinContextWindow 验证上下文窗口来自内置模型表。
func TestLoadLLMBuiltinContextWindow(t *testing.T) {
	clearContextEnvironment(t)
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TIMEZONE", "UTC")
	t.Setenv("EGENT_LLM_PROVIDER", "openai")
	t.Setenv("EGENT_LLM_MODEL", "workbuddy/deepseek-v4.1-flash")
	t.Setenv("EGENT_LLM_CONTEXT_WINDOW", "64000")
	t.Setenv("EGENT_LLM_MAX_TOKENS", "4096")
	t.Setenv("EGENT_LLM_API_KEY", "test-key")

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.LLM.ContextWindow != 1_000_000 {
		t.Fatalf("ContextWindow = %d, want 1000000", loaded.LLM.ContextWindow)
	}
	if loaded.LLM.MaxTokens != DefaultMaxTokens {
		t.Fatalf("MaxTokens = %d, want %d", loaded.LLM.MaxTokens, DefaultMaxTokens)
	}

	t.Setenv("EGENT_LLM_MODEL", "test-model")
	loaded, err = Load()
	if err != nil {
		t.Fatalf("Load() unknown model error = %v", err)
	}
	if loaded.LLM.ContextWindow != DefaultContextWindow {
		t.Fatalf(
			"ContextWindow = %d, want %d",
			loaded.LLM.ContextWindow,
			DefaultContextWindow,
		)
	}
}

// TestLoadLLMWebSearchToggle 验证联网搜索开关的默认值、开启和非法值处理。
func TestLoadLLMWebSearchToggle(t *testing.T) {
	clearContextEnvironment(t)
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TIMEZONE", "UTC")
	t.Setenv("EGENT_LLM_PROVIDER", "openai")
	t.Setenv("EGENT_LLM_MODEL", "test-model")
	t.Setenv("EGENT_LLM_API_KEY", "test-key")

	t.Setenv("EGENT_WEB_SEARCH_ENABLED", "")
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.LLM.WebSearch {
		t.Fatal("WebSearch = true, want false by default")
	}

	t.Setenv("EGENT_WEB_SEARCH_ENABLED", "true")
	loaded, err = Load()
	if err != nil {
		t.Fatalf("Load() enabled error = %v", err)
	}
	if !loaded.LLM.WebSearch {
		t.Fatal("WebSearch = false, want true")
	}

	t.Setenv("EGENT_WEB_SEARCH_ENABLED", "not-a-bool")
	if _, err := Load(); err == nil {
		t.Fatal("Load() invalid error = nil, want boolean validation error")
	}
}

// TestLoadLLMUnifiedConnection 验证两种协议共用同一组地址和密钥配置。
func TestLoadLLMUnifiedConnection(t *testing.T) {
	for _, provider := range []Provider{ProviderOpenAI, ProviderAnthropic} {
		t.Run(string(provider), func(t *testing.T) {
			clearContextEnvironment(t)
			clearObservabilityEnvironment(t)
			t.Setenv("EGENT_TIMEZONE", "UTC")
			t.Setenv("EGENT_LLM_PROVIDER", string(provider))
			t.Setenv("EGENT_LLM_MODEL", "test-model")
			t.Setenv("EGENT_LLM_API_KEY", "unified-key")
			t.Setenv("EGENT_LLM_BASE_URL", "https://llm.example.com/v1")

			loaded, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if loaded.LLM.APIKey != "unified-key" {
				t.Fatalf("APIKey = %q, want unified-key", loaded.LLM.APIKey)
			}
			if loaded.LLM.BaseURL != "https://llm.example.com/v1" {
				t.Fatalf(
					"BaseURL = %q, want https://llm.example.com/v1",
					loaded.LLM.BaseURL,
				)
			}
		})
	}
}

// TestLoadLLMRequiresUnifiedAPIKey 验证旧提供商密钥不会再被隐式读取。
func TestLoadLLMRequiresUnifiedAPIKey(t *testing.T) {
	clearContextEnvironment(t)
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TIMEZONE", "UTC")
	t.Setenv("EGENT_LLM_PROVIDER", "openai")
	t.Setenv("EGENT_LLM_MODEL", "test-model")
	t.Setenv("EGENT_LLM_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "legacy-key")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want missing EGENT_LLM_API_KEY error")
	}
}

// TestResolveContextWindow 验证内置模型表的匹配规则。
func TestResolveContextWindow(t *testing.T) {
	tests := []struct {
		name   string
		model  string
		want   int
		wantOK bool
	}{
		{
			name:   "精确匹配",
			model:  "gpt-6.2-astra",
			want:   1_050_000,
			wantOK: true,
		},
		{
			name:   "快照后缀",
			model:  "gpt-6.2-astra-2026-11-17",
			want:   1_050_000,
			wantOK: true,
		},
		{
			name:   "Codex 顶级模型窗口",
			model:  "codex/gpt-6.2-sol",
			want:   500_000,
			wantOK: true,
		},
		{
			name:   "路由组顶级模型窗口",
			model:  "auto/gpt-6.2-sol",
			want:   1_000_000,
			wantOK: true,
		},
		{
			name:   "第三方网关低价模型窗口",
			model:  "workbuddy-ai/gpt-6-luna",
			want:   1_000_000,
			wantOK: true,
		},
		{
			name:   "第三方网关 DeepSeek 窗口",
			model:  "workbuddy-ai/deepseek-v4.1-flash",
			want:   1_000_000,
			wantOK: true,
		},
		{
			name:   "Codex 路由覆盖",
			model:  "codex/gpt-6-astra",
			want:   272_000,
			wantOK: true,
		},
		{
			name:   "协议前缀",
			model:  "openai/gpt-6.2-astra",
			want:   1_050_000,
			wantOK: true,
		},
		{
			name:   "Anthropic 日期后缀",
			model:  "claude-opus-4-5-20251101",
			want:   200_000,
			wantOK: true,
		},
		{
			name:   "Bedrock 路由",
			model:  "us.anthropic.claude-sonnet-4-5-20250929-v1:0",
			want:   200_000,
			wantOK: true,
		},
		{
			name:   "DeepSeek",
			model:  "deepseek/deepseek-v4.1-flash-1017",
			want:   1_048_576,
			wantOK: true,
		},
		{
			name:   "通义千问",
			model:  "qwen/qwen3-coder-plus",
			want:   1_000_000,
			wantOK: true,
		},
		{
			name:   "Kimi",
			model:  "moonshotai/kimi-k3",
			want:   1_048_576,
			wantOK: true,
		},
		{
			name:   "多级网关前缀",
			model:  "openrouter/anthropic/claude-opus-4-5",
			want:   200_000,
			wantOK: true,
		},
		{
			name:   "Fireworks 前缀",
			model:  "accounts/fireworks/models/kimi-k3",
			want:   1_048_576,
			wantOK: true,
		},
		{
			name:   "GLM",
			model:  "z-ai/glm-5.3-flash",
			want:   1_000_000,
			wantOK: true,
		},
		{
			name:   "豆包",
			model:  "volcengine/doubao-seed-2.1-pro-260915",
			want:   1_024_000,
			wantOK: true,
		},
		{
			name:   "MiniMax",
			model:  "minimax/MiniMax-M3",
			want:   1_000_000,
			wantOK: true,
		},
		{
			name:   "阶跃",
			model:  "stepfun/step-5-preview",
			want:   1_000_000,
			wantOK: true,
		},
		{
			name:   "混元",
			model:  "tencent/hy4-preview",
			want:   1_048_576,
			wantOK: true,
		},
		{
			name:   "Gemini",
			model:  "google/gemini-3-pro-preview",
			want:   1_048_576,
			wantOK: true,
		},
		{
			name:   "Mistral",
			model:  "mistralai/mistral-large-latest",
			want:   1_048_576,
			wantOK: true,
		},
		{
			name:   "Cohere",
			model:  "cohere/command-a-plus-05-2026",
			want:   128_000,
			wantOK: true,
		},
		{
			name:   "Grok",
			model:  "x-ai/grok-4.5",
			want:   500_000,
			wantOK: true,
		},
		{
			name:   "Meta Llama",
			model:  "meta-llama/llama-4-scout-17b-instruct",
			want:   10_000_000,
			wantOK: true,
		},
		{
			name:   "Perplexity",
			model:  "perplexity/sonar-pro",
			want:   200_000,
			wantOK: true,
		},
		{
			name:   "最长前缀优先",
			model:  "gpt-5.4-mini-2026",
			want:   400_000,
			wantOK: true,
		},
		{
			name:   "完整快照表",
			model:  "deepreinforce/ornith-1.5-122b",
			want:   262_144,
			wantOK: true,
		},
		{
			name:   "未知模型",
			model:  "gpt-7",
			want:   DefaultContextWindow,
			wantOK: false,
		},
		{
			name:   "不匹配相似前缀",
			model:  "gpt-6.2-astrax",
			want:   DefaultContextWindow,
			wantOK: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := resolveContextWindow(test.model)
			if got != test.want || ok != test.wantOK {
				t.Fatalf(
					"resolveContextWindow(%q) = (%d, %t), want (%d, %t)",
					test.model,
					got,
					ok,
					test.want,
					test.wantOK,
				)
			}
		})
	}
}

// TestLoadLLMFixedReasoningSummary 验证推理摘要固定为 auto，仅由配置层提供，
// 不再读取 EGENT_LLM_REASONING_SUMMARY 环境变量。
func TestLoadLLMFixedReasoningSummary(t *testing.T) {
	clearContextEnvironment(t)
	clearObservabilityEnvironment(t)
	t.Setenv("EGENT_TIMEZONE", "UTC")
	t.Setenv("EGENT_LLM_PROVIDER", "openai")
	t.Setenv("EGENT_LLM_MODEL", "test-model")
	t.Setenv("EGENT_LLM_API_KEY", "test-key")
	t.Setenv("EGENT_LLM_REASONING_SUMMARY", "off")

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.LLM.ReasoningSummary != DefaultReasoningSummary {
		t.Fatalf(
			"ReasoningSummary = %q, want %q",
			loaded.LLM.ReasoningSummary,
			DefaultReasoningSummary,
		)
	}
}

// TestLoadLLMModelOptional 验证模型名可以留空，交给启动时的列表选择。
func TestLoadLLMModelOptional(t *testing.T) {
	clearEgentEnvironment(t)
	t.Setenv("EGENT_TIMEZONE", "UTC")
	t.Setenv("EGENT_LLM_PROVIDER", "openai")
	t.Setenv("EGENT_LLM_API_KEY", "test-key")

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.LLM.Model != "" {
		t.Fatalf("Model = %q, want empty", loaded.LLM.Model)
	}
	if loaded.LLM.ModelFromEnv {
		t.Fatal("ModelFromEnv = true, want false without EGENT_LLM_MODEL")
	}
	if loaded.LLM.ContextWindow != DefaultContextWindow {
		t.Fatalf(
			"ContextWindow = %d, want %d",
			loaded.LLM.ContextWindow,
			DefaultContextWindow,
		)
	}
}

// TestLoadLLMSubagentModel 验证子 Agent 模型的来源和空值语义。
func TestLoadLLMSubagentModel(t *testing.T) {
	clearEgentEnvironment(t)
	t.Setenv("EGENT_TIMEZONE", "UTC")
	t.Setenv("EGENT_LLM_PROVIDER", "anthropic")
	t.Setenv("EGENT_LLM_API_KEY", "test-key")

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.LLM.SubagentModel != "" {
		t.Fatalf("SubagentModel = %q, want empty by default", loaded.LLM.SubagentModel)
	}

	t.Setenv("EGENT_LLM_SUBAGENT_MODEL", "claude-haiku-4-5")
	loaded, err = Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.LLM.SubagentModel != "claude-haiku-4-5" {
		t.Fatalf("SubagentModel = %q, want claude-haiku-4-5", loaded.LLM.SubagentModel)
	}
}

// TestLoadLLMModelFromEnv 验证环境变量模型会被标记，启动时不被选中记录覆盖。
func TestLoadLLMModelFromEnv(t *testing.T) {
	clearEgentEnvironment(t)
	t.Setenv("EGENT_TIMEZONE", "UTC")
	t.Setenv("EGENT_LLM_PROVIDER", "openai")
	t.Setenv("EGENT_LLM_MODEL", "gpt-5-codex")
	t.Setenv("EGENT_LLM_API_KEY", "test-key")

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !loaded.LLM.ModelFromEnv {
		t.Fatal("ModelFromEnv = false, want true with EGENT_LLM_MODEL")
	}
	if loaded.LLM.Model != "gpt-5-codex" {
		t.Fatalf("Model = %q, want gpt-5-codex", loaded.LLM.Model)
	}
}
