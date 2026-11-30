package llm

import "github.com/jiawei666/egent/domain"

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
