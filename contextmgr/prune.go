package contextmgr

import (
	"fmt"
	"unicode/utf8"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// truncationStats 汇总工具结果截断的数量和字节数。
type truncationStats struct {
	// Results 是被截断的工具结果数量。
	Results int
	// Bytes 是被省略内容的总字节数。
	Bytes int
}

// projectionStats 记录一次上下文投影的预算、丢弃范围和 token 数。
type projectionStats struct {
	// EstimatedInputTokens 是投影后请求的估算输入 token 数。
	EstimatedInputTokens int
	// InputLimit 是输入请求的硬 token 上限。
	InputLimit int
	// TargetInputTokens 是正常裁剪希望达到的 token 目标。
	TargetInputTokens int
	// DroppedMessages 是从请求视图中移除的消息数量。
	DroppedMessages int
	// DroppedStart 是首个被移除消息在原切片中的下标。
	DroppedStart int
	// DroppedEnd 是最后一个被移除消息之后的下标。
	DroppedEnd int
	// DroppedTokens 是被移除消息的估算 token 数。
	DroppedTokens int
}

// messageGroup 表示不可拆分的一组消息，例如助手工具调用及其结果。
type messageGroup struct {
	// start 是组内首个消息的下标。
	start int
	// end 是组后一个位置的下标。
	end int
	// tokens 是该组消息的估算 token 数。
	tokens int
}

// truncateToolResults 复制消息并截断超出上限的工具结果内容。
func truncateToolResults(
	messages []domain.Message,
	maxBytes int,
) ([]domain.Message, truncationStats) {
	result := make([]domain.Message, len(messages))
	var stats truncationStats

	for messageIndex, message := range messages {
		cloned := message
		cloned.Parts = make([]domain.ContentPart, len(message.Parts))
		for partIndex, part := range message.Parts {
			switch value := part.(type) {
			case domain.ToolResultPart:
				content, truncated, removed := truncateText(value.Content, maxBytes, "")
				if truncated {
					stats.Results++
					stats.Bytes += removed
					value.Content = content
				}
				cloned.Parts[partIndex] = value
			case *domain.ToolResultPart:
				if value == nil {
					cloned.Parts[partIndex] = part
					continue
				}
				content, truncated, removed := truncateText(value.Content, maxBytes, "")
				copied := *value
				if truncated {
					stats.Results++
					stats.Bytes += removed
					copied.Content = content
				}
				cloned.Parts[partIndex] = &copied
			default:
				cloned.Parts[partIndex] = part
			}
		}
		result[messageIndex] = cloned
	}
	return result, stats
}

// truncateText 保留文本首尾并插入截断标记，返回新文本、是否截断和省略字节数。
func truncateText(content string, maxBytes int, toolName string) (string, bool, int) {
	if maxBytes <= 0 || len(content) <= maxBytes {
		return content, false, 0
	}

	resultLabel := "tool result"
	if toolName != "" {
		resultLabel = fmt.Sprintf("tool %q result", toolName)
	}
	format := "\n\n...[%s truncated; original %d bytes, omitted %d bytes]...\n\n"
	maxMarker := fmt.Sprintf(format, resultLabel, len(content), len(content))
	contentBudget := maxBytes - len(maxMarker)
	if contentBudget < 2 {
		return maxMarker, true, len(content)
	}

	headBytes := contentBudget * 3 / 4
	tailBytes := contentBudget - headBytes
	head := validPrefix(content, headBytes)
	tail := validSuffix(content, tailBytes)
	omitted := len(content) - len(head) - len(tail)
	marker := fmt.Sprintf(format, resultLabel, len(content), omitted)
	return head + marker + tail, true, omitted
}

// validPrefix 返回不超过指定字节数且以完整 UTF-8 字符结尾的前缀。
func validPrefix(value string, length int) string {
	if length >= len(value) {
		return value
	}
	if length <= 0 {
		return ""
	}
	for length > 0 && !utf8.RuneStart(value[length]) {
		length--
	}
	return value[:length]
}

// validSuffix 返回不超过指定字节数且从完整 UTF-8 字符开始的后缀。
func validSuffix(value string, length int) string {
	if length >= len(value) {
		return value
	}
	if length <= 0 {
		return ""
	}
	start := len(value) - length
	for start < len(value) && !utf8.RuneStart(value[start]) {
		start++
	}
	return value[start:]
}

// projectMessages 按预算从旧到新丢弃消息组，并计算丢弃范围。
func projectMessages(
	messages []domain.Message,
	fixedTokens int,
	budget Budget,
	estimator *tokenEstimator,
) ([]domain.Message, projectionStats, error) {
	stats := projectionStats{
		InputLimit:        budget.InputLimit,
		TargetInputTokens: budget.TargetInputTokens,
	}
	stats.EstimatedInputTokens = fixedTokens + estimator.estimateMessages(messages)
	if stats.EstimatedInputTokens <= budget.TargetInputTokens {
		return messages, stats, nil
	}

	groups := groupMessages(messages, estimator)
	if len(groups) == 0 {
		if stats.EstimatedInputTokens > budget.InputLimit {
			return nil, stats, fmt.Errorf(
				"%w: request framing needs %d tokens, hard limit is %d",
				apperrors.ErrContextBudgetExceeded,
				stats.EstimatedInputTokens,
				budget.InputLimit,
			)
		}
		return messages, stats, nil
	}
	retainStart := retentionStart(groups, budget.RetainTokens)
	droppedGroups := 0
	for droppedGroups < retainStart &&
		stats.EstimatedInputTokens > budget.TargetInputTokens {
		stats.EstimatedInputTokens -= groups[droppedGroups].tokens
		stats.DroppedMessages += groups[droppedGroups].end - groups[droppedGroups].start
		droppedGroups++
	}

	for droppedGroups < len(groups)-1 &&
		stats.EstimatedInputTokens > budget.InputLimit {
		stats.EstimatedInputTokens -= groups[droppedGroups].tokens
		stats.DroppedMessages += groups[droppedGroups].end - groups[droppedGroups].start
		droppedGroups++
	}

	if droppedGroups > 0 {
		stats.DroppedStart = groups[0].start
		stats.DroppedEnd = groups[droppedGroups].start
		for index := 0; index < droppedGroups; index++ {
			stats.DroppedTokens += groups[index].tokens
		}
	}

	stats.EstimatedInputTokens = fixedTokens +
		estimator.estimateMessages(messages[groups[droppedGroups].start:])
	if stats.EstimatedInputTokens > budget.InputLimit {
		return nil, stats, fmt.Errorf(
			"%w: compacted input needs %d tokens, hard limit is %d",
			apperrors.ErrContextBudgetExceeded,
			stats.EstimatedInputTokens,
			budget.InputLimit,
		)
	}
	return messages[groups[droppedGroups].start:], stats, nil
}

// groupMessages 把工具调用及其连续工具结果合并为不可拆分的投影单元。
func groupMessages(
	messages []domain.Message,
	estimator *tokenEstimator,
) []messageGroup {
	groups := make([]messageGroup, 0, len(messages))
	for start := 0; start < len(messages); {
		end := start + 1
		if hasToolCall(messages[start]) {
			for end < len(messages) && messages[end].Role == domain.RoleTool {
				end++
			}
		} else if messages[start].Role == domain.RoleTool {
			for end < len(messages) && messages[end].Role == domain.RoleTool {
				end++
			}
		}
		groups = append(groups, messageGroup{
			start:  start,
			end:    end,
			tokens: estimator.estimateMessages(messages[start:end]),
		})
		start = end
	}
	return groups
}

// retentionStart 从末尾向前选择至少保留一组并满足保留 token 目标的起点。
func retentionStart(groups []messageGroup, retainTokens int) int {
	if len(groups) == 0 {
		return 0
	}
	start := len(groups) - 1
	retained := groups[start].tokens
	// 始终至少保留最新一组。若最近尾部的 token 仍少于保留目标，更旧的组依然
	// 可以被压缩；否则一个很短的尾部后面紧跟一条巨大的旧消息会阻塞全部进度。
	for start > 1 && retained < retainTokens {
		start--
		retained += groups[start].tokens
	}
	return start
}

// hasToolCall 报告消息是否包含工具调用分段。
func hasToolCall(message domain.Message) bool {
	for _, part := range message.Parts {
		switch part.(type) {
		case domain.ToolCallPart, *domain.ToolCallPart:
			return true
		}
	}
	return false
}

// compactKeepStart 返回主动压缩时保留部分的起始下标。
//
// 主动压缩按历史自身的比例保留，而不是像自动压缩那样按窗口比例保留。自动
// 压缩由超出预算触发，丢弃量天然足够大；主动压缩由用户手动触发，历史可能
// 远小于窗口，按窗口比例保留会导致只压得动一两组消息，摘要反而比被替换的
// 历史更长，必然被校验拒绝。返回 0 表示没有值得压缩的更早内容。
func compactKeepStart(
	messages []domain.Message,
	estimator *tokenEstimator,
) int {
	if len(messages) == 0 {
		return 0
	}
	groups := groupMessages(messages, estimator)
	total := 0
	for _, group := range groups {
		total += group.tokens
	}
	retainStart := retentionStart(
		groups,
		int(float64(total)*compactRetainRatio),
	)
	if retainStart <= 0 {
		return 0
	}
	dropped := 0
	for _, group := range groups[:retainStart] {
		dropped += group.tokens
	}
	// 被替换的历史不到摘要的最小开销时，压缩只会让上下文变长。
	if dropped < compactMinDropTokens {
		return 0
	}
	return groups[retainStart].start
}
