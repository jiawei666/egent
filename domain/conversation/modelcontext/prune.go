package modelcontext

import (
	"fmt"
	"unicode/utf8"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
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
	// TrimEnd 是裁到保留水位时的丢弃结束下标；与 DroppedEnd 相同表示
	// 保留水位之外没有更多可压缩的历史。
	TrimEnd int
	// TrimTokens 是裁到保留水位时被移除消息的估算 token 数。
	TrimTokens int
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
	messages []convmessage.Message,
	maxBytes int,
) ([]convmessage.Message, truncationStats) {
	result := make([]convmessage.Message, len(messages))
	var stats truncationStats

	for messageIndex, message := range messages {
		cloned := message
		cloned.Parts = make([]convmessage.ContentPart, len(message.Parts))
		for partIndex, part := range message.Parts {
			switch value := part.(type) {
			case convmessage.ToolResultPart:
				content, truncated, removed := truncateText(value.Content, maxBytes, "")
				if truncated {
					stats.Results++
					stats.Bytes += removed
					value.Content = content
				}
				cloned.Parts[partIndex] = value
			case *convmessage.ToolResultPart:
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

// actualUsage 是提供商在最近一次响应里上报的真实输入用量。
//
// 零值表示还没有真实用量，此时只能估算整个请求。有值时 tokens 已经包含系统
// 指令、工具定义和 coveredMessages 条历史，剩下的历史才是需要估算的新增部分。
type actualUsage struct {
	// tokens 是提供商上报的输入 token 数。
	tokens int
	// coveredMessages 是这个数覆盖的历史消息条数。
	coveredMessages int
}

// requestInputTokens 返回保留 messages[index:] 时的请求输入 token 数。
//
// 有提供商实际用量时只估算它没覆盖到的部分；没有时估算系统指令、工具定义和
// 全部消息。裁掉的消息如果落在实际用量覆盖的范围内，要从实际用量里减掉。
func requestInputTokens(
	estimator *tokenEstimator,
	messages []convmessage.Message,
	index int,
	promptTokens int,
	actual actualUsage,
) int {
	if actual.tokens <= 0 {
		return promptTokens + estimator.estimateMessages(messages[index:])
	}
	if index < actual.coveredMessages {
		return actual.tokens -
			estimator.estimateMessages(messages[:index]) +
			estimator.estimateMessages(messages[actual.coveredMessages:])
	}
	return actual.tokens + estimator.estimateMessages(messages[index:])
}

// projectMessages 按预算从旧到新丢弃消息组，并计算丢弃范围。
func projectMessages(
	messages []convmessage.Message,
	promptTokens int,
	actual actualUsage,
	budget Budget,
	estimator *tokenEstimator,
) ([]convmessage.Message, projectionStats, error) {
	stats := projectionStats{
		InputLimit:        budget.InputLimit,
		TargetInputTokens: budget.TargetInputTokens,
	}
	stats.EstimatedInputTokens = requestInputTokens(
		estimator,
		messages,
		0,
		promptTokens,
		actual,
	)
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
	stats.TrimEnd = stats.DroppedEnd
	stats.TrimTokens = stats.DroppedTokens

	// 触发压缩时需要一次裁到保留水位
	if retainStart > droppedGroups {
		stats.TrimEnd = groups[retainStart].start
		stats.TrimTokens = 0
		for index := 0; index < retainStart; index++ {
			stats.TrimTokens += groups[index].tokens
		}
	}

	stats.EstimatedInputTokens = requestInputTokens(
		estimator,
		messages,
		groups[droppedGroups].start,
		promptTokens,
		actual,
	)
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
	messages []convmessage.Message,
	estimator *tokenEstimator,
) []messageGroup {
	groups := make([]messageGroup, 0, len(messages))
	for start := 0; start < len(messages); {
		end := start + 1
		if hasToolCall(messages[start]) {
			for end < len(messages) && messages[end].Role == convmessage.RoleTool {
				end++
			}
		} else if messages[start].Role == convmessage.RoleTool {
			for end < len(messages) && messages[end].Role == convmessage.RoleTool {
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
func hasToolCall(message convmessage.Message) bool {
	for _, part := range message.Parts {
		switch part.(type) {
		case convmessage.ToolCallPart, *convmessage.ToolCallPart:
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
	messages []convmessage.Message,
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
	// 没有可压缩的消息：留下的已经覆盖全部历史。
	if retainStart <= 0 {
		return 0
	}
	kept := 0
	for _, group := range groups[retainStart:] {
		kept += group.tokens
	}
	// 按保留比例算下来只剩最后一条消息：历史本来就短，压完等于把整段历史换成
	// 一份摘要，没有收益。
	if kept <= groups[len(groups)-1].tokens {
		return 0
	}
	dropped := 0
	for _, group := range groups[:retainStart] {
		dropped += group.tokens
	}
	// 被替换的历史不到一份摘要的开销时，压缩只会让上下文变长。
	if dropped < compactMinDropTokens {
		return 0
	}
	return groups[retainStart].start
}

// ToolAdmission 描述工具结果进入模型历史时的裁剪结果。
type ToolAdmission struct {
	// Result 是实际进入模型请求的工具结果。
	Result convmessage.ToolResultPart
	// OriginalBytes 是工具结果原始内容的字节数。
	OriginalBytes int
	// RetainedBytes 是裁剪后保留内容的字节数。
	RetainedBytes int
	// Truncated 表示工具结果是否被截断。
	Truncated bool
}
