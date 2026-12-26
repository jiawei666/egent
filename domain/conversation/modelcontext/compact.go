package modelcontext

import (
	"context"
	"errors"
	"fmt"
	"time"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

const (
	// DefaultSummaryMaxTokens 是摘要模型单次输出的默认上限，沿用 DeepSeek
	// Harness 的默认值。它不是主模型的上下文窗口，也不是普通对话的输出上限。
	DefaultSummaryMaxTokens = 64 * 1024

	// SummaryOpenTag 标记检查点里摘要正文的起始。
	SummaryOpenTag = "<compacted-summary>"
	// SummaryCloseTag 标记检查点里摘要正文的结束。
	SummaryCloseTag = "</compacted-summary>"

	// compactRetainRatio 是主动压缩原样保留的近期历史比例。
	//
	// 自动压缩按窗口比例保留，因为它由超出预算触发、需要为后续步骤预留空间；
	// 主动压缩由用户手动触发，历史长度与窗口无关，因此按历史自身的比例保留。
	// 取 0.2：用户手动触发就是要腾出空间，只压一半往往还需要再按一次；留两成
	// 又能保住当前任务最近说过的话。
	compactRetainRatio = 0.2

	// compactMinDropTokens 是主动压缩愿意交给摘要的最小 token 数。
	//
	// 摘要至少要写满固定的章节结构（实测三四千 token），被替换的历史太短时
	// 摘要反而更长，压缩只会让上下文变大。这种历史直接跳过：不白调一次摘要
	// 模型，也不向用户报错。
	compactMinDropTokens = 4000
)

// CheckpointPreamble 说明这是一条自动生成的上下文检查点，而不是新的用户请求。
const CheckpointPreamble = "This is an automatically generated checkpoint condensing an earlier span of the conversation to free up context. Treat the captured context as established background and build on it without restating it. Continue the task directly from the messages that follow, without acknowledging this checkpoint."

// CompactionInstruction 是追加在被压缩历史之后的摘要指令。
//
// 摘要模型必须返回纯 Markdown 文本，并保留固定的八个章节。提示词中的
// 文件路径、命令、错误信息、标识符和数字必须原样保留，方便后续恢复工作。
const CompactionInstruction = `You are now acting as a compaction engine for this AI coding assistant. Condense the conversation ABOVE into a structured checkpoint that lets another model resume the work with no loss of essential context.

Output EXACTLY the Markdown structure below: keep every section, in order. Use terse bullets, not prose paragraphs. Write "(none)" for an empty section — never drop a section.

## Primary Request and Intent
- [the user's original and evolving goals; quote verbatim where the exact wording matters]

## Key Technical Concepts
- [technologies, frameworks, patterns, and conventions in play]

## Files and Code
- [exact path: why it matters, key changes or snippets]

## Errors and Fixes
- [error: how it was resolved, plus any related user feedback]

## Pending Jobs
- [explicitly requested work not yet completed]

## Current Work
- [precisely what was in progress at this checkpoint]

## Next Step
- [the single next action, directly in line with the most recent request, or "(none)"]

## Critical Context
- [decisions and their rationale, constraints, user preferences, open questions, data needed to continue]

Rules:
- Write concise English engineering prose. Preserve exact file paths, commands, error strings, identifiers, numeric values, function signatures, and syntax fragments.
- Capture user feedback and explicit instructions faithfully, especially corrections.
- Do NOT mention this summarization request or that the context was compacted.
- Output only the checkpoint text: do not call any tool or take any other action.
- If the conversation already contains a <compacted-summary> block, it is a PRIOR checkpoint. Do not copy it forward verbatim: preserve still-true facts, drop stale ones, and merge newer information into a single consolidated summary under the same structure.`

// FrameSummary 把摘要模型返回的正文包装成持久化检查点消息内容。
func FrameSummary(summary string) string {
	return CheckpointPreamble + "\n\n" + SummaryOpenTag + "\n" + summary + "\n" + SummaryCloseTag
}

// cloneContextMessages 复制消息及其分段切片，避免摘要过程修改调用方数据。
func cloneContextMessages(messages []convmessage.Message) []convmessage.Message {
	cloned := make([]convmessage.Message, len(messages))
	for index, message := range messages {
		message.Parts = append([]convmessage.ContentPart(nil), message.Parts...)
		cloned[index] = message
	}
	return cloned
}

// SummaryRequest 描述压缩一段连续旧消息时使用的辅助模型请求。
type SummaryRequest struct {
	// Model 是执行摘要的模型；为空时使用摘要器配置的模型。
	Model string
	// InitialInstruction 是摘要请求沿用会话的基础系统指令。
	InitialInstruction string
	// Messages 是等待压缩的连续历史消息。
	Messages []convmessage.Message
	// MaxTokens 是摘要输出允许使用的最大 token 数。
	MaxTokens int
}

// SummaryResult 是一次摘要调用返回的纯文本结果。
type SummaryResult struct {
	// Text 是模型生成的摘要正文。
	Text string
	// Model 是实际执行摘要的模型标识。
	Model string
	// Usage 是摘要请求的 token 用量。
	Usage LLMUsage
}

// Summarizer 生成上下文压缩摘要。
//
// 消费方只需一次摘要调用；实现可以与推理共用同一个模型提供商，压缩算法则用
// 可控的摘要结果独立测试。
type Summarizer interface {
	// Summarize 把一段连续旧消息压缩成检查点正文。
	Summarize(context.Context, SummaryRequest) (SummaryResult, error)
}

// CompactSession 主动压缩历史。
//
// 与 PrepareRequestWithCompaction 的入参和摘要逻辑完全一致，区别只在触发
// 条件：自动压缩看窗口阈值，这里不看，只要还有值得压缩的更早历史就压缩。
// 保留多少按历史自身的比例决定（compactRetainRatio），而不是像自动压缩那样
// 按窗口比例保留。
func (m *Manager) CompactSession(
	ctx context.Context,
	request HistoryRequest,
	limits ModelLimits,
	summarizer Summarizer,
) (Preparation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil {
		return Preparation{}, fmt.Errorf("context: manager is nil")
	}
	limits = m.applyLimits(limits)
	budget, err := resolveBudget(limits, request.MaxTokens, m.config)
	if err != nil {
		return Preparation{}, err
	}

	messages, truncation := truncateToolResults(
		request.Messages,
		budget.ToolResultMaxBytes,
	)
	promptTokens := m.estimator.scaled(request.PromptTokens)
	request.Messages = messages
	if request.MaxTokens <= 0 {
		request.MaxTokens = budget.OutputReserve
	}
	preparation := Preparation{
		Request:              request,
		Budget:               budget,
		EstimatedInputTokens: promptTokens + m.estimator.estimateMessages(messages),
		TruncatedResults:     truncation.Results,
		TruncatedBytes:       truncation.Bytes,
	}

	keepFrom := compactKeepStart(messages, m.estimator)
	if keepFrom <= 0 {
		return preparation, nil
	}

	dropped := messages[:keepFrom]
	stats := projectionStats{
		InputLimit:           budget.InputLimit,
		TargetInputTokens:    budget.TargetInputTokens,
		EstimatedInputTokens: preparation.EstimatedInputTokens,
		DroppedMessages:      keepFrom,
		DroppedStart:         0,
		DroppedEnd:           keepFrom,
		DroppedTokens:        m.estimator.estimateMessages(dropped),
	}
	prepared, err := m.applyCompaction(
		ctx,
		preparation,
		messages,
		stats,
		promptTokens,
		budget,
		limits,
		summarizer,
	)
	if err != nil {
		return Preparation{}, err
	}
	if errors.Is(prepared.CompactionError, apperrors.ErrContextCompactNoGain) {
		// 主动压缩没有收益时静默跳过：用户按 /compact 得到的应该是「没有可压缩
		// 的历史」，而不是一条失败。
		prepared.CompactionError = nil
		prepared.Compaction = nil
	}
	return prepared, nil
}

// applyCompaction 把 stats 指定的旧消息摘要成检查点，并重建请求视图。
//
// 自动裁剪和主动压缩共用这段摘要逻辑，只是“丢掉哪一段”的来源不同。
// 轮次内自动压缩会一次裁到保留水位（stats.TrimEnd）：只裁到目标预算会让
// 上下文长期贴着触发线，每次压缩只腾出几个百分点，很快又要重压一次。
func (m *Manager) applyCompaction(
	ctx context.Context,
	preparation Preparation,
	messages []convmessage.Message,
	stats projectionStats,
	promptTokens int,
	budget Budget,
	limits ModelLimits,
	summarizer Summarizer,
) (Preparation, error) {
	request := preparation.Request
	if summarizer == nil || stats.DroppedMessages == 0 ||
		stats.DroppedEnd <= stats.DroppedStart {
		return preparation, nil
	}

	keepFrom := stats.DroppedEnd
	droppedTokens := stats.DroppedTokens
	if stats.TrimEnd > keepFrom {
		keepFrom = stats.TrimEnd
		droppedTokens = stats.TrimTokens
	}
	dropped := messages[stats.DroppedStart:keepFrom]
	summary, summarizeErr := summarizer.Summarize(ctx, SummaryRequest{
		Model:              request.Model,
		InitialInstruction: request.InitialInstruction,
		Messages:           cloneContextMessages(dropped),
		MaxTokens:          m.summaryMaxTokens(limits),
	})
	if summarizeErr != nil {
		preparation.CompactionError = summarizeErr
		return preparation, nil
	}

	startSequence, endSequence := droppedSequenceRange(dropped)
	compactionID := newCompactionID()
	// 摘要消息占据被替代范围的起始序号，保证重载后的顺序与内存一致。
	summaryMessage := convmessage.Message{
		ID:       newCompactionMessageID(),
		Sequence: startSequence,
		Role:     convmessage.RoleUser,
		Source: convmessage.MessageSource{
			Kind:         convmessage.MessageSourceCompaction,
			CompactionID: compactionID,
		},
		Parts:     []convmessage.ContentPart{convmessage.TextPart{Text: FrameSummary(summary.Text)}},
		CreatedAt: time.Now(),
	}
	afterTokens := m.estimator.estimateMessages([]convmessage.Message{summaryMessage})
	if afterTokens >= droppedTokens {
		// 摘要不比被替换的历史小，压缩没有收益。
		preparation.CompactionError = fmt.Errorf(
			"%w: summary (%d) is not smaller than the replaced history (%d)",
			apperrors.ErrContextCompactNoGain,
			afterTokens,
			droppedTokens,
		)
		return preparation, nil
	}

	compacted := make([]convmessage.Message, 0, 1+len(messages)-keepFrom)
	compacted = append(compacted, summaryMessage)
	compacted = append(compacted, messages[keepFrom:]...)
	totalTokens := promptTokens + m.estimator.estimateMessages(compacted)
	if totalTokens > budget.InputLimit {
		// 压缩后仍然放不下，这次压缩没有解决问题。
		preparation.CompactionError = fmt.Errorf(
			"%w: compacted request still exceeds input limit (%d > %d)",
			apperrors.ErrContextCompactNoGain,
			totalTokens,
			budget.InputLimit,
		)
		return preparation, nil
	}

	shadowedIDs := make([]string, 0, len(dropped))
	for _, message := range dropped {
		if message.ID != "" {
			shadowedIDs = append(shadowedIDs, message.ID)
		}
	}
	preparation.Request.Messages = compacted
	preparation.EstimatedInputTokens = totalTokens
	preparation.Compaction = &ContextCompaction{
		ID:                 compactionID,
		Summary:            summary.Text,
		SummaryMessage:     summaryMessage,
		ShadowedMessages:   cloneContextMessages(dropped),
		ShadowedMessageIDs: shadowedIDs,
		StartSequence:      startSequence,
		EndSequence:        endSequence,
		BeforeTokens:       droppedTokens,
		AfterTokens:        afterTokens,
		Model:              summary.Model,
		Usage:              summary.Usage,
		CreatedAt:          time.Now(),
	}
	return preparation, nil
}

// summaryMaxTokens 返回不超过主模型输出上限的摘要 token 预算。
func (m *Manager) summaryMaxTokens(limits ModelLimits) int {
	maxTokens := m.config.SummaryMaxTokens
	if maxTokens > limits.MaxOutputTokens {
		maxTokens = limits.MaxOutputTokens
	}
	if maxTokens <= 0 {
		return DefaultSummaryMaxTokens
	}
	return maxTokens
}

// droppedSequenceRange 计算被丢弃消息中最小的持久化序号范围。
func droppedSequenceRange(messages []convmessage.Message) (int64, int64) {
	var start, end int64
	for _, message := range messages {
		if message.Sequence <= 0 {
			continue
		}
		if start == 0 || message.Sequence < start {
			start = message.Sequence
		}
		if message.Sequence > end {
			end = message.Sequence
		}
	}
	return start, end
}

// newCompactionMessageID 生成压缩摘要消息的临时标识。
func newCompactionMessageID() string {
	return fmt.Sprintf("compaction-message-%d", time.Now().UnixNano())
}

// newCompactionID 生成压缩检查点的临时标识。
func newCompactionID() string {
	return fmt.Sprintf("compaction-%d", time.Now().UnixNano())
}
