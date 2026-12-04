package llm

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/jiawei666/egent/config"
)

const (
	// modelListTimeout 是拉取提供商模型列表的最长等待时间。
	modelListTimeout = 5 * time.Second
	// modelListMax 是单次列出的模型上限，避免异常网关的无尽分页拖住启动。
	modelListMax = 500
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

// modelLister 是适配器额外实现的模型列表查询能力。
type modelLister interface {
	// ListModels 返回提供商账号可用的对话模型标识。
	ListModels(ctx context.Context) ([]string, error)
}

// ListModels 返回当前提供商账号可用的对话模型标识，保持提供商返回顺序。
func ListModels(ctx context.Context) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()

	lister, err := newModelLister()
	if err != nil {
		return nil, err
	}
	return lister.ListModels(ctx)
}

// newModelLister 按当前配置的提供商创建模型列表客户端。
func newModelLister() (modelLister, error) {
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

// ListModels 列出 OpenAI 账号可用的模型标识。
func (client *OpenAI) ListModels(ctx context.Context) ([]string, error) {
	ids := make([]string, 0, 64)
	pager := client.client.Models.ListAutoPaging(ctx)
	for pager.Next() {
		ids = append(ids, pager.Current().ID)
		if len(ids) >= modelListMax {
			break
		}
	}
	if err := pager.Err(); err != nil {
		return nil, fmt.Errorf("openai: list models: %w", err)
	}
	return filterChatModels(ids), nil
}

// ListModels 列出 Anthropic 账号可用的模型标识。
//
// 已经退休的模型不再接受推理请求，直接从候选里去掉；已弃用的模型仍然可用，
// 保留在列表中供用户选择。
func (client *Anthropic) ListModels(ctx context.Context) ([]string, error) {
	ids := make([]string, 0, 32)
	pager := client.client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	for pager.Next() {
		model := pager.Current()
		if model.Lifecycle == anthropic.ModelInfoLifecycleRetired {
			continue
		}
		ids = append(ids, model.ID)
		if len(ids) >= modelListMax {
			break
		}
	}
	if err := pager.Err(); err != nil {
		return nil, fmt.Errorf("anthropic: list models: %w", err)
	}
	return filterChatModels(ids), nil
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
