package config

import "strings"

const (
	// DefaultContextWindow 是未知模型使用的保守上下文窗口。
	DefaultContextWindow = 1_000_000
	// DefaultMaxTokens 是单次响应的固定输出上限。
	DefaultMaxTokens = 32_768
	// DefaultReasoningSummary 是 OpenAI 请求固定的推理摘要级别。
	DefaultReasoningSummary = "auto"
)

// builtinModelContext 描述一个内置模型上下文窗口条目。
type builtinModelContext struct {
	// prefix 是模型名前缀，完整名称和带日期、标签后缀的名称都可以匹配。
	prefix string
	// contextWindow 是模型允许接收的上下文窗口 token 数。
	contextWindow int
}

// builtinModelContexts 是随程序发布的大模型窗口校准表。
//
// 这里只放主流模型族和内部路由覆盖；其他精确模型 ID 由生成表补全。
// 匹配时选择最长前缀，避免宽泛模型族覆盖更具体的模型。
var builtinModelContexts = []builtinModelContext{
	// egent 内部路由。
	{prefix: "workbuddy/deepseek-v4.1-flash", contextWindow: 1_000_000},
	{prefix: "auto/deepseek-v4.1-flash", contextWindow: 1_000_000},
	{prefix: "codex/gpt-6.2-astra", contextWindow: 272_000},
	{prefix: "codex/gpt-6-astra", contextWindow: 272_000},
	{prefix: "codex/gpt-6-luna", contextWindow: 272_000},
	// 同一模型在不同网关下的窗口不一致，按各自上限分别校准。
	{prefix: "codex/gpt-6.2-sol", contextWindow: 500_000},
	{prefix: "auto/gpt-6.2-sol", contextWindow: 1_000_000},
	{prefix: "auto/gpt-6-luna", contextWindow: 1_000_000},
	{prefix: "workbuddy-ai/deepseek-v4.1-flash", contextWindow: 1_000_000},
	{prefix: "workbuddy-ai/gpt-6.2-sol", contextWindow: 1_000_000},
	{prefix: "workbuddy-ai/gpt-6-luna", contextWindow: 1_000_000},

	// OpenAI。
	{prefix: "gpt-6.2-astra", contextWindow: 1_050_000},
	{prefix: "gpt-6.2-sol", contextWindow: 1_050_000},
	{prefix: "gpt-6.2-terra", contextWindow: 1_050_000},
	{prefix: "gpt-6.1-sol", contextWindow: 1_050_000},
	{prefix: "gpt-6.1-terra", contextWindow: 1_050_000},
	{prefix: "gpt-6-astra", contextWindow: 1_050_000},
	{prefix: "gpt-6-luna", contextWindow: 1_050_000},
	{prefix: "gpt-6-sol", contextWindow: 1_050_000},
	{prefix: "gpt-5.6-luna", contextWindow: 1_050_000},
	{prefix: "gpt-5.6-sol", contextWindow: 1_050_000},
	{prefix: "gpt-5.6-terra", contextWindow: 1_050_000},
	{prefix: "gpt-5.6-cyber", contextWindow: 400_000},
	{prefix: "gpt-5.6", contextWindow: 1_050_000},
	{prefix: "gpt-5.5-pro", contextWindow: 1_050_000},
	{prefix: "gpt-5.5-instant", contextWindow: 400_000},
	{prefix: "gpt-5.5", contextWindow: 1_050_000},
	{prefix: "gpt-5.4-image-2", contextWindow: 272_000},
	{prefix: "gpt-5.4-nano", contextWindow: 400_000},
	{prefix: "gpt-5.4-mini", contextWindow: 400_000},
	{prefix: "gpt-5.4-pro", contextWindow: 1_050_000},
	{prefix: "gpt-5.4", contextWindow: 1_050_000},
	{prefix: "gpt-5.3-codex-spark", contextWindow: 128_000},
	{prefix: "gpt-5.3-codex", contextWindow: 400_000},
	{prefix: "gpt-5.3", contextWindow: 400_000},
	{prefix: "gpt-5.2-pro", contextWindow: 400_000},
	{prefix: "gpt-5.2-codex", contextWindow: 400_000},
	{prefix: "gpt-5.2", contextWindow: 400_000},
	{prefix: "gpt-5.1-codex", contextWindow: 400_000},
	{prefix: "gpt-5.1", contextWindow: 400_000},
	{prefix: "gpt-5-mini", contextWindow: 400_000},
	{prefix: "gpt-5-nano", contextWindow: 400_000},
	{prefix: "gpt-5", contextWindow: 400_000},
	{prefix: "gpt-4.1-mini", contextWindow: 1_047_576},
	{prefix: "gpt-4.1-nano", contextWindow: 1_047_576},
	{prefix: "gpt-4.1", contextWindow: 1_047_576},
	{prefix: "gpt-4o-mini", contextWindow: 128_000},
	{prefix: "gpt-4o", contextWindow: 128_000},
	{prefix: "gpt-4-turbo", contextWindow: 128_000},
	{prefix: "gpt-3.5-turbo", contextWindow: 16_385},
	{prefix: "gpt-oss", contextWindow: 131_072},
	{prefix: "o1-pro", contextWindow: 200_000},
	{prefix: "o1", contextWindow: 200_000},
	{prefix: "o3-pro", contextWindow: 200_000},
	{prefix: "o3-mini", contextWindow: 200_000},
	{prefix: "o3", contextWindow: 200_000},
	{prefix: "o4-mini", contextWindow: 200_000},

	// Anthropic。
	{prefix: "claude-opus-5-5", contextWindow: 1_000_000},
	{prefix: "claude-opus-5", contextWindow: 1_000_000},
	{prefix: "claude-opus-4-8", contextWindow: 1_000_000},
	{prefix: "claude-opus-4-7", contextWindow: 1_000_000},
	{prefix: "claude-opus-4-6", contextWindow: 1_000_000},
	{prefix: "claude-opus-4-5", contextWindow: 200_000},
	{prefix: "claude-opus-4-1", contextWindow: 200_000},
	{prefix: "claude-opus-4", contextWindow: 200_000},
	{prefix: "claude-sonnet-5-5", contextWindow: 1_000_000},
	{prefix: "claude-sonnet-5", contextWindow: 1_000_000},
	{prefix: "claude-sonnet-4-6", contextWindow: 1_000_000},
	{prefix: "claude-sonnet-4-5", contextWindow: 200_000},
	{prefix: "claude-sonnet-4", contextWindow: 200_000},
	{prefix: "claude-haiku-5-5", contextWindow: 1_000_000},
	{prefix: "claude-haiku-5", contextWindow: 1_000_000},
	{prefix: "claude-haiku-4-5", contextWindow: 200_000},
	{prefix: "claude-haiku-4", contextWindow: 200_000},
	{prefix: "claude-fable-5-2", contextWindow: 1_000_000},
	{prefix: "claude-fable-5-1", contextWindow: 1_000_000},
	{prefix: "claude-fable-5", contextWindow: 1_000_000},
	{prefix: "claude-3-7-sonnet", contextWindow: 200_000},
	{prefix: "claude-3-5-sonnet", contextWindow: 200_000},
	{prefix: "claude-3-5-haiku", contextWindow: 200_000},
	{prefix: "claude-3-haiku", contextWindow: 200_000},

	// Google。
	{prefix: "gemini-4", contextWindow: 1_048_576},
	{prefix: "gemini-3.8-live", contextWindow: 131_072},
	{prefix: "gemini-3.8", contextWindow: 1_048_576},
	{prefix: "gemini-3.7", contextWindow: 1_048_576},
	{prefix: "gemini-3.6", contextWindow: 1_048_576},
	{prefix: "gemini-3.5-live", contextWindow: 131_072},
	{prefix: "gemini-3.5", contextWindow: 1_048_576},
	{prefix: "gemini-3.1-flash-live", contextWindow: 131_072},
	{prefix: "gemini-3.1-flash-image", contextWindow: 65_536},
	{prefix: "gemini-3.1", contextWindow: 1_048_576},
	{prefix: "gemini-3-pro-image", contextWindow: 65_536},
	{prefix: "gemini-3-flash-preview", contextWindow: 1_048_576},
	{prefix: "gemini-3", contextWindow: 1_048_576},
	{prefix: "gemini-2.5-flash-image", contextWindow: 32_768},
	{prefix: "gemini-2.5", contextWindow: 1_048_576},
	{prefix: "gemini-2.0", contextWindow: 1_048_576},
	{prefix: "gemini-flash", contextWindow: 1_048_576},
	{prefix: "gemma-4", contextWindow: 262_144},
	{prefix: "gemma-3", contextWindow: 131_072},
	{prefix: "gemma-2", contextWindow: 8_192},
	{prefix: "deep-research", contextWindow: 1_048_576},

	// DeepSeek。
	{prefix: "deepseek-v4.1-flash", contextWindow: 1_048_576},
	{prefix: "deepseek-v4-flash", contextWindow: 1_048_576},
	{prefix: "deepseek-v4-pro", contextWindow: 1_048_576},
	{prefix: "deepseek-v4", contextWindow: 1_048_576},
	{prefix: "deepseek-v3.2", contextWindow: 128_000},
	{prefix: "deepseek-v3.1", contextWindow: 128_000},
	{prefix: "deepseek-v3", contextWindow: 128_000},
	{prefix: "deepseek-r1", contextWindow: 128_000},
	{prefix: "deepseek-chat", contextWindow: 128_000},
	{prefix: "deepseek-reasoner", contextWindow: 128_000},
	{prefix: "deepseek-ocr", contextWindow: 8_192},

	// 阿里通义千问。
	{prefix: "qwen-long", contextWindow: 10_000_000},
	{prefix: "qwen3.8-max", contextWindow: 1_000_000},
	{prefix: "qwen3.8-plus", contextWindow: 1_000_000},
	{prefix: "qwen3.8-flash", contextWindow: 1_000_000},
	{prefix: "qwen3.8", contextWindow: 262_144},
	{prefix: "qwen3.7-max", contextWindow: 262_144},
	{prefix: "qwen3.7-plus", contextWindow: 1_000_000},
	{prefix: "qwen3.7-flash", contextWindow: 1_000_000},
	{prefix: "qwen3.7", contextWindow: 262_144},
	{prefix: "qwen3.6-max", contextWindow: 262_144},
	{prefix: "qwen3.6-plus", contextWindow: 1_000_000},
	{prefix: "qwen3.6-flash", contextWindow: 1_000_000},
	{prefix: "qwen3.6", contextWindow: 262_144},
	{prefix: "qwen3.5-plus", contextWindow: 1_000_000},
	{prefix: "qwen3.5-flash", contextWindow: 1_000_000},
	{prefix: "qwen3.5", contextWindow: 262_144},
	{prefix: "qwen3-coder-plus", contextWindow: 1_000_000},
	{prefix: "qwen3-coder-flash", contextWindow: 1_000_000},
	{prefix: "qwen3-coder-next", contextWindow: 262_144},
	{prefix: "qwen3-coder", contextWindow: 262_144},
	{prefix: "qwen3-max", contextWindow: 262_144},
	{prefix: "qwen3-vl-plus", contextWindow: 262_144},
	{prefix: "qwen3-vl", contextWindow: 262_144},
	{prefix: "qwen3", contextWindow: 131_072},
	{prefix: "qwen-max", contextWindow: 131_072},
	{prefix: "qwen-plus", contextWindow: 1_000_000},
	{prefix: "qwen-flash", contextWindow: 1_000_000},
	{prefix: "qwen-turbo", contextWindow: 1_000_000},
	{prefix: "qwen-vl-max", contextWindow: 131_072},
	{prefix: "qwen-vl-plus", contextWindow: 262_144},
	{prefix: "qwen2.5", contextWindow: 32_768},
	{prefix: "qwen2-5", contextWindow: 32_768},
	{prefix: "qwq", contextWindow: 32_768},

	// 月之暗面 Kimi。
	{prefix: "kimi-k3.1-pro", contextWindow: 1_048_576},
	{prefix: "kimi-k3.1", contextWindow: 1_048_576},
	{prefix: "kimi-k3", contextWindow: 1_048_576},
	{prefix: "kimi-k2.8", contextWindow: 1_048_576},
	{prefix: "kimi-k2.7-code", contextWindow: 262_144},
	{prefix: "kimi-k2.6", contextWindow: 262_144},
	{prefix: "kimi-k2.5", contextWindow: 262_144},
	{prefix: "kimi-k2", contextWindow: 131_072},
	{prefix: "kimi-k1.5", contextWindow: 128_000},
	{prefix: "moonshot-v1-128k", contextWindow: 131_072},
	{prefix: "moonshot-v1-32k", contextWindow: 32_768},
	{prefix: "moonshot-v1-8k", contextWindow: 8_192},

	// 智谱 GLM。
	{prefix: "glm-5.4", contextWindow: 1_000_000},
	{prefix: "glm-5.3-flash", contextWindow: 1_000_000},
	{prefix: "glm-5.3", contextWindow: 1_000_000},
	{prefix: "glm-5.2", contextWindow: 1_000_000},
	{prefix: "glm-5.1", contextWindow: 200_000},
	{prefix: "glm-5", contextWindow: 204_800},
	{prefix: "glm-4.7", contextWindow: 204_800},
	{prefix: "glm-4.6", contextWindow: 204_800},
	{prefix: "glm-4.5", contextWindow: 131_072},
	{prefix: "glm-4", contextWindow: 131_072},
	{prefix: "autoglm", contextWindow: 65_536},

	// 字节豆包。
	{prefix: "doubao-seed-2.1-pro", contextWindow: 1_024_000},
	{prefix: "doubao-seed-2.1-lite", contextWindow: 1_024_000},
	{prefix: "doubao-seed-2.1-turbo", contextWindow: 262_144},
	{prefix: "doubao-seed-2-1-pro", contextWindow: 1_024_000},
	{prefix: "doubao-seed-2-1-lite", contextWindow: 1_024_000},
	{prefix: "doubao-seed-2-1-turbo", contextWindow: 262_144},
	{prefix: "doubao-seed-2.0", contextWindow: 256_000},
	{prefix: "doubao-seed-2-0", contextWindow: 256_000},
	{prefix: "doubao-seed-1.8", contextWindow: 256_000},
	{prefix: "doubao-seed-1-8", contextWindow: 256_000},
	{prefix: "doubao-seed-1.6", contextWindow: 256_000},
	{prefix: "doubao-seed-1-6", contextWindow: 256_000},
	{prefix: "doubao-1.5", contextWindow: 128_000},
	{prefix: "seed-2.1-pro", contextWindow: 1_024_000},
	{prefix: "seed-2.1-lite", contextWindow: 1_024_000},
	{prefix: "seed-2.1-turbo", contextWindow: 262_144},
	{prefix: "seed-2.0", contextWindow: 256_000},
	{prefix: "seed-1.8", contextWindow: 256_000},
	{prefix: "seed-1.6", contextWindow: 256_000},
	{prefix: "ui-tars", contextWindow: 128_000},

	// MiniMax。
	{prefix: "minimax-m3.1-flash", contextWindow: 1_000_000},
	{prefix: "minimax-m3.1", contextWindow: 1_000_000},
	{prefix: "minimax-m3", contextWindow: 1_000_000},
	{prefix: "minimax-m2.7", contextWindow: 204_800},
	{prefix: "minimax-m2.5", contextWindow: 204_800},
	{prefix: "minimax-m2.1", contextWindow: 204_800},
	{prefix: "minimax-m2", contextWindow: 204_800},
	{prefix: "minimax-m1", contextWindow: 1_000_000},
	{prefix: "minimax-text", contextWindow: 1_000_000},

	// 阶跃星辰。
	{prefix: "step-5-preview", contextWindow: 1_000_000},
	{prefix: "step-3.7-flash", contextWindow: 262_144},
	{prefix: "step-3.5-flash", contextWindow: 262_144},
	{prefix: "step-1o", contextWindow: 32_768},

	// 腾讯混元。
	{prefix: "hy4", contextWindow: 1_048_576},
	{prefix: "hy3", contextWindow: 262_144},
	{prefix: "hunyuan-t1", contextWindow: 128_000},
	{prefix: "hunyuan-turbos", contextWindow: 128_000},

	// 百度文心。
	{prefix: "ernie-5.5-flash", contextWindow: 1_024_000},
	{prefix: "ernie-5.0", contextWindow: 128_000},
	{prefix: "ernie-4.5", contextWindow: 128_000},
	{prefix: "ernie-light", contextWindow: 1_024_000},
	{prefix: "cobuddy", contextWindow: 131_072},

	// 科大讯飞星火。
	{prefix: "pro-128k", contextWindow: 131_072},
	{prefix: "spark-pro-128k", contextWindow: 131_072},
	{prefix: "spark-4.0", contextWindow: 8_192},
	{prefix: "4.0ultra", contextWindow: 8_192},
	{prefix: "generalv3.5", contextWindow: 8_192},
	{prefix: "generalv3", contextWindow: 8_192},
	{prefix: "generalv2", contextWindow: 8_192},

	// 零一万物。
	{prefix: "yi-lightning", contextWindow: 16_384},
	{prefix: "yi-34b-200k", contextWindow: 200_000},

	// 小米 MiMo 和其他国内模型。
	{prefix: "mimo-v2.6-pro", contextWindow: 1_048_576},
	{prefix: "mimo-v2.6-flash", contextWindow: 262_144},
	{prefix: "mimo-v2.5-pro", contextWindow: 1_048_576},
	{prefix: "mimo-v2.5", contextWindow: 262_144},
	{prefix: "mimo-v2-pro", contextWindow: 1_048_576},
	{prefix: "mimo-v2-flash", contextWindow: 262_144},
	{prefix: "longcat-2.5", contextWindow: 1_048_576},
	{prefix: "longcat-2.0", contextWindow: 1_048_576},
	{prefix: "ling-3.2-flash", contextWindow: 1_048_576},
	{prefix: "ling-3.1-flash", contextWindow: 1_048_576},
	{prefix: "ling-3.0", contextWindow: 262_144},

	// Meta。
	{prefix: "llama-4-scout", contextWindow: 10_000_000},
	{prefix: "llama-4-maverick", contextWindow: 1_048_576},
	{prefix: "llama-3.3", contextWindow: 131_072},
	{prefix: "llama-3.2", contextWindow: 131_072},
	{prefix: "llama-3.1", contextWindow: 131_072},
	{prefix: "llama-3", contextWindow: 8_192},
	{prefix: "muse-spark", contextWindow: 1_048_576},
	{prefix: "muse-wonder", contextWindow: 1_048_576},
	{prefix: "muse-ember", contextWindow: 1_048_576},

	// Mistral。
	{prefix: "mistral-large-4", contextWindow: 1_048_576},
	{prefix: "mistral-large-latest", contextWindow: 1_048_576},
	{prefix: "mistral-large", contextWindow: 1_048_576},
	{prefix: "mistral-medium", contextWindow: 262_144},
	{prefix: "mistral-small", contextWindow: 262_144},
	{prefix: "ministral", contextWindow: 262_144},
	{prefix: "codestral", contextWindow: 256_000},
	{prefix: "devstral", contextWindow: 262_144},
	{prefix: "magistral", contextWindow: 262_144},
	{prefix: "pixtral", contextWindow: 131_072},
	{prefix: "mixtral", contextWindow: 65_536},
	{prefix: "mistral-nemo", contextWindow: 131_072},
	{prefix: "voxtral", contextWindow: 32_768},

	// Cohere。
	{prefix: "command-a-plus", contextWindow: 128_000},
	{prefix: "command-a", contextWindow: 256_000},
	{prefix: "command-r", contextWindow: 128_000},
	{prefix: "north-mini-code", contextWindow: 256_000},
	{prefix: "c4ai-aya", contextWindow: 128_000},

	// xAI。
	{prefix: "grok-4.20", contextWindow: 1_000_000},
	{prefix: "grok-4.3", contextWindow: 1_000_000},
	{prefix: "grok-4.7", contextWindow: 500_000},
	{prefix: "grok-4.6", contextWindow: 500_000},
	{prefix: "grok-4.5", contextWindow: 500_000},
	{prefix: "grok-4.1-fast", contextWindow: 2_000_000},
	{prefix: "grok-4-fast", contextWindow: 2_000_000},
	{prefix: "grok-code-fast", contextWindow: 256_000},
	{prefix: "grok-build", contextWindow: 256_000},

	// Amazon、AI21、Perplexity、NVIDIA 和其他国际模型。
	{prefix: "nova-2-lite", contextWindow: 1_000_000},
	{prefix: "nova-premier", contextWindow: 1_000_000},
	{prefix: "nova-pro", contextWindow: 300_000},
	{prefix: "nova-lite", contextWindow: 300_000},
	{prefix: "nova-micro", contextWindow: 128_000},
	{prefix: "jamba", contextWindow: 256_000},
	{prefix: "sonar-pro", contextWindow: 200_000},
	{prefix: "sonar-deep-research", contextWindow: 128_000},
	{prefix: "sonar-reasoning-pro", contextWindow: 128_000},
	{prefix: "sonar", contextWindow: 128_000},
	{prefix: "nemotron-3.5-super", contextWindow: 1_048_576},
	{prefix: "nemotron-3-ultra", contextWindow: 1_048_576},
	{prefix: "nemotron-3-super", contextWindow: 1_000_000},
	{prefix: "nemotron-3-nano", contextWindow: 1_048_576},
	{prefix: "llama-3.1-nemotron", contextWindow: 131_072},
	{prefix: "phi-4", contextWindow: 128_000},
	{prefix: "granite", contextWindow: 128_000},
}

// builtinModelNamespaces 是常见网关和厂商的模型名前缀。
//
// 仅在完整模型名和逐层去除命名空间后的名称都未命中时使用，避免提前破坏
// 真实的模型 ID。
var builtinModelNamespaces = []string{
	"accounts/fireworks/models/",
	"cloudflare-ai-gateway/",
	"azure-openai/",
	"bedrock-runtime/",
	"huggingface/",
	"openrouter/",
	"siliconflow/",
	"vertex-ai/",
	"vertex_ai/",
	"volcengine/",
	"modelscope/",
	"lambda-ai/",
	"deepinfra/",
	"fireworks/",
	"together/",
	"dashscope/",
	"lmstudio/",
	"llamacpp/",
	"hyperbolic/",
	"replicate/",
	"baseten/",
	"mistralai/",
	"deepseek-ai/",
	"moonshotai/",
	"moonshot-ai/",
	"bytedance-seed/",
	"01-ai/",
	"zero-one-ai/",
	"stepfun-ai/",
	"zhipu-ai/",
	"minimaxai/",
	"minimaxi/",
	"iflytek/",
	"xfyun/",
	"baichuan/",
	"lingyiwanwu/",
	"nemotron/",
	"perplexity/",
	"microsoft/",
	"snowflake/",
	"nousresearch/",
	"arcee-ai/",
	"nano-gpt/",
	"aimlapi/",
	"novita/",
	"nebius/",
	"groq/",
	"targon/",
	"lambda/",
	"vercel/",
	"kilo/",
	"vllm/",
	"ollama/",
	"bedrock/",
	"openai/",
	"anthropic/",
	"google/",
	"google-vertex/",
	"deepseek/",
	"alibaba/",
	"qwenlm/",
	"qwen/",
	"moonshot/",
	"z-ai/",
	"zai/",
	"zhipu/",
	"zhipuai/",
	"x-ai/",
	"xai/",
	"mistral/",
	"meta-llama/",
	"meta/",
	"cohere/",
	"nvidia/",
	"minimax/",
	"bytedance/",
	"doubao/",
	"tencent/",
	"hunyuan/",
	"stepfun/",
	"baidu/",
	"xiaomi/",
	"inclusionai/",
	"ai21/",
	"amazon/",
	"azure/",
	"ibm/",
	"writer/",
	"rekaai/",
	"reka/",
	"aion-labs/",
	"@cf/",
}

// ContextWindowFor 返回模型名对应的上下文窗口，未知模型使用保守默认值。
//
// 运行时切换模型时由调用方重新查询，不在启动时固化。
func ContextWindowFor(model string) int {
	window, _ := resolveContextWindow(model)
	return window
}

// resolveContextWindow 按模型名查询内置上下文窗口。
func resolveContextWindow(model string) (int, bool) {
	normalized := strings.ToLower(strings.TrimSpace(model))
	if normalized == "" {
		return DefaultContextWindow, false
	}

	candidates := modelNameCandidates(normalized)
	for _, candidate := range candidates {
		if contextWindow, ok := matchLongestModelContext(candidate, builtinModelContexts); ok {
			return contextWindow, true
		}
	}
	for _, candidate := range candidates {
		if contextWindow, ok := builtinModelWindowByID[candidate]; ok {
			return contextWindow, true
		}
	}
	return DefaultContextWindow, false
}

// modelNameCandidates 生成从完整名称到去命名空间名称的查询顺序。
func modelNameCandidates(model string) []string {
	candidates := make([]string, 0, 6)
	seen := make(map[string]struct{})
	appendCandidate := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return
		}
		if _, ok := seen[candidate]; ok {
			return
		}
		seen[candidate] = struct{}{}
		candidates = append(candidates, candidate)
	}

	appendCandidate(model)
	current := model
	for {
		stripped, ok := stripKnownModelNamespace(current)
		if !ok {
			break
		}
		appendCandidate(stripped)
		current = stripped
	}

	initialCount := len(candidates)
	for index := 0; index < initialCount; index++ {
		if stripped, ok := stripBedrockRoute(candidates[index]); ok {
			appendCandidate(stripped)
		}
	}
	return candidates
}

// stripKnownModelNamespace 去除最长匹配的已知网关或厂商命名空间。
func stripKnownModelNamespace(model string) (string, bool) {
	bestPrefix := ""
	for _, prefix := range builtinModelNamespaces {
		if len(prefix) <= len(bestPrefix) || !strings.HasPrefix(model, prefix) {
			continue
		}
		bestPrefix = prefix
	}
	if bestPrefix == "" {
		return "", false
	}
	return strings.TrimPrefix(model, bestPrefix), true
}

// stripBedrockRoute 去除 Bedrock 区域和厂商前缀。
func stripBedrockRoute(model string) (string, bool) {
	original := model
	for _, region := range []string{
		"us-gov.",
		"global.",
		"apac.",
		"us.",
		"eu.",
		"ca.",
		"sa.",
		"jp.",
		"au.",
		"uk.",
		"me.",
	} {
		if strings.HasPrefix(model, region) {
			model = strings.TrimPrefix(model, region)
			break
		}
	}
	for _, vendor := range []string{
		"anthropic.",
		"amazon.",
		"mistral.",
		"cohere.",
		"deepseek.",
		"openai.",
		"nvidia.",
		"writer.",
		"ai21.",
		"meta.",
		"qwen.",
		"stability.",
	} {
		if strings.HasPrefix(model, vendor) {
			model = strings.TrimPrefix(model, vendor)
			break
		}
	}
	if model == original || model == "" {
		return "", false
	}
	return model, true
}

// matchLongestModelContext 返回最长匹配前缀对应的上下文窗口。
func matchLongestModelContext(model string, entries []builtinModelContext) (int, bool) {
	bestLength := -1
	bestContextWindow := 0
	for _, entry := range entries {
		if len(entry.prefix) < bestLength || !modelPrefixMatches(model, entry.prefix) {
			continue
		}
		bestLength = len(entry.prefix)
		bestContextWindow = entry.contextWindow
	}
	return bestContextWindow, bestLength >= 0
}

// modelPrefixMatches 判断模型名是否匹配内置前缀，并限制后缀边界。
func modelPrefixMatches(model, prefix string) bool {
	if model == prefix {
		return true
	}
	if !strings.HasPrefix(model, prefix) {
		return false
	}
	suffix := model[len(prefix):]
	return strings.HasPrefix(suffix, "-") ||
		strings.HasPrefix(suffix, ":") ||
		strings.HasPrefix(suffix, "@")
}
