package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jiawei666/egent/config"
)

const (
	// modelListTimeout 是拉取提供商模型列表的最长等待时间。
	modelListTimeout = 5 * time.Second
	// modelListMax 是单次列出的模型上限，避免异常网关的无尽分页拖住启动。
	modelListMax = 500
	// modelListMaxBytes 是模型列表响应允许读取的最大字节数。
	modelListMaxBytes = 4 << 20
)

// nonChatModelMarkers 是模型标识中表示非对话能力的片段。
//
// 提供商的列表接口不标注能力，只能按名称排除向量、语音和图像模型，否则
// “默认选第一个”很容易落到不能对话的模型上。被排除的模型仍可用
// EGENT_LLM_MODEL 手工指定。
var nonChatModelMarkers = []string{
	"embed",
	"tts",
	"whisper",
	"transcribe",
	"dall-e",
	"image",
	"moderation",
	"rerank",
	"realtime",
	"audio",
	"sora",
	"computer-use",
}

// modelCatalog 是适配器额外实现的模型目录能力。
//
// 两个方法指向同一个模型列表端点、共用同一份凭据，所以放在一个接口里；
// 提供商读不到窗口时返回空结果，由内置模型表兜底。
type modelCatalog interface {
	// ListModels 返回提供商账号可用的对话模型标识。
	ListModels(ctx context.Context) ([]string, error)
	// ModelContextWindows 返回提供商上报的模型上下文窗口，按模型标识索引。
	ModelContextWindows(ctx context.Context) (map[string]int, error)
}

// ListModels 返回当前提供商账号可用的对话模型标识，保持提供商返回顺序。
func ListModels(ctx context.Context) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()

	catalog, err := newModelCatalog()
	if err != nil {
		return nil, err
	}
	return catalog.ListModels(ctx)
}

// newModelCatalog 按当前配置的提供商创建模型目录客户端。
func newModelCatalog() (modelCatalog, error) {
	switch config.Default.LLM.Provider {
	case config.ProviderOpenAI:
		return NewOpenAI()
	case config.ProviderAnthropic:
		return NewAnthropic()
	default:
		return nil, fmt.Errorf(
			"unsupported LLM provider %q: call config.Load first",
			config.Default.LLM.Provider,
		)
	}
}

// filterChatModels 过滤非对话模型、空标识和重复项，保持原有顺序。
func filterChatModels(ids []string) []string {
	filtered := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		if !isChatModel(id) {
			continue
		}
		seen[id] = struct{}{}
		filtered = append(filtered, id)
	}
	return filtered
}

// isChatModel 按模型名判断它是否是对话模型。
func isChatModel(id string) bool {
	normalized := strings.ToLower(id)
	for _, marker := range nonChatModelMarkers {
		if strings.Contains(normalized, marker) {
			return false
		}
	}
	return true
}

// modelWindowProbe 是网关模型列表里可能出现的上下文窗口字段。
//
// litellm、one-api、vLLM 之类的网关会在 /models 的每一项里附带窗口信息，
// 字段名不统一：官方 SDK 只保留 id，所以这里单独解析原始 JSON。
type modelWindowProbe struct {
	// Data 是模型条目列表。
	Data []struct {
		// ID 是模型标识。
		ID string `json:"id"`
		// ContextWindow 是总上下文窗口，语义与 ModelLimits.ContextWindow 一致。
		ContextWindow int `json:"context_window"`
		// ContextLength 是部分网关使用的等价字段。
		ContextLength int `json:"context_length"`
		// MaxInputTokens 是只上报输入上限时的字段。
		MaxInputTokens int `json:"max_input_tokens"`
		// MaxOutputTokens 是输出上限，用于把输入上限折算成总窗口。
		MaxOutputTokens int `json:"max_output_tokens"`
	} `json:"data"`
}

// ModelContextWindows 返回当前提供商上报的模型上下文窗口。
//
// 只有配置了自定义 API 地址（网关）时才有结果：官方接口不返回窗口，适配器
// 返回空结果，由内置模型表兜底。
func ModelContextWindows(ctx context.Context) (map[string]int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()

	catalog, err := newModelCatalog()
	if err != nil {
		return nil, err
	}
	return catalog.ModelContextWindows(ctx)
}

// modelListURL 返回模型列表地址。
//
// 自定义地址覆盖的是整个前缀，请求路径直接接在后面，和 SDK 调用会话接口的
// 方式一致（`{base_url}/responses`），因此这里不额外插 `/v1`。
func modelListURL() (string, bool) {
	baseURL := strings.TrimRight(strings.TrimSpace(config.Default.LLM.BaseURL), "/")
	if baseURL == "" {
		return "", false
	}
	return baseURL + "/models", true
}

// modelWindowsFromGateway 请求模型列表并解析窗口字段。
//
// authorize 由适配器提供：两家提供商的鉴权头不同，解析逻辑则完全一致。
func modelWindowsFromGateway(
	ctx context.Context,
	authorize func(*http.Request),
) (map[string]int, error) {
	endpoint, ok := modelListURL()
	if !ok {
		return nil, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build model list request: %w", err)
	}
	if authorize != nil {
		authorize(request)
	}
	request.Header.Set("Accept", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("list model windows: %w", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list model windows: status %d", response.StatusCode)
	}

	var payload modelWindowProbe
	if err := json.NewDecoder(io.LimitReader(response.Body, modelListMaxBytes)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode model windows: %w", err)
	}

	models := make(map[string]int, len(payload.Data))
	for _, model := range payload.Data {
		id := strings.TrimSpace(model.ID)
		if id == "" {
			continue
		}
		if window := modelWindowValue(model.ContextWindow, model.ContextLength, model.MaxInputTokens, model.MaxOutputTokens); window > 0 {
			models[id] = window
		}
	}
	return models, nil
}

// modelWindowValue 从网关字段推导总上下文窗口。
//
// context_window 和 context_length 本身就是总窗口；只给了输入上限时，用配置的
// 输出预留或网关上报的输出上限把它折算回总窗口。
func modelWindowValue(contextWindow, contextLength, maxInput, maxOutput int) int {
	if contextWindow > 0 {
		return contextWindow
	}
	if contextLength > 0 {
		return contextLength
	}
	if maxInput <= 0 {
		return 0
	}
	if maxOutput <= 0 {
		maxOutput = config.Default.LLM.MaxTokens
	}
	return maxInput + maxOutput
}
