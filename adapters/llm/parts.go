package llm

import (
	"fmt"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// withoutToolCalls 返回移除工具调用分段后的内容副本。
func withoutToolCalls(parts []domain.ContentPart) []domain.ContentPart {
	filtered := make([]domain.ContentPart, 0, len(parts))
	for _, part := range parts {
		switch part.(type) {
		case domain.ToolCallPart, *domain.ToolCallPart:
			continue
		default:
			filtered = append(filtered, part)
		}
	}
	return filtered
}

// hasAnswerParts 报告输出分段中是否有可交付内容：正文、工具调用或搜索结果。
//
// 只有推理等不可交付内容时视为空响应；两个协议适配器共用这份判定。
func hasAnswerParts(parts []domain.ContentPart) bool {
	for _, part := range parts {
		switch value := part.(type) {
		case domain.TextPart:
			if strings.TrimSpace(value.Text) != "" {
				return true
			}
		case *domain.TextPart:
			if value != nil && strings.TrimSpace(value.Text) != "" {
				return true
			}
		case domain.ToolCallPart, *domain.ToolCallPart:
			return true
		case domain.WebSearchPart, *domain.WebSearchPart:
			return true
		}
	}
	return false
}

// emptyAnswerError 构造「响应没有可交付内容」的错误，并标记为可重试。
//
// 走到这里说明请求已经正常结束却没有正文：多数是网关或上游的瞬时异常，
// 此时本轮还没有输出过增量，重发不会重复输出。
func emptyAnswerError(provider, responseID string) error {
	return markRetryableLLMError(fmt.Errorf(
		"%s: response %s has no text, tool calls, or search results",
		provider,
		responseID,
	))
}
