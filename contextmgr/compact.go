package contextmgr

import (
	"context"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/domain"
)

const (
	// DefaultSummaryMaxTokens 是摘要模型单次输出的默认上限，沿用 DeepSeek
	// Harness 的默认值。它不是主模型的上下文窗口，也不是普通对话的输出上限。
	DefaultSummaryMaxTokens = 64 * 1024

	// SummaryOpenTag 和 SummaryCloseTag 标记检查点中的摘要正文。
	SummaryOpenTag  = "<compacted-summary>"
	SummaryCloseTag = "</compacted-summary>"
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

// SummaryRequest 描述压缩一段连续旧消息时使用的辅助模型请求。
type SummaryRequest struct {
	// Model 是执行摘要的模型；为空时使用摘要器配置的模型。
	Model string
	// InitialInstruction 是摘要请求沿用会话的基础系统指令。
	InitialInstruction string
	// Messages 是等待压缩的连续历史消息。
	Messages []domain.Message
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
	Usage domain.LLMUsage
}

// LLMSummarizer 通过一次独立模型调用执行压缩指令。
//
// 复放历史后会追加压缩指令作为最后一条用户消息，以保持对提示缓存友好的请求
// 结构。摘要器只接受文本输出。
type LLMSummarizer struct {
	// model 是执行摘要请求的语言模型。
	model domain.LLM
	// modelName 是请求未指定模型时使用的默认模型标识。
	modelName string
}

// NewLLMSummarizer 创建一个由指定语言模型驱动的摘要器。
func NewLLMSummarizer(model domain.LLM, modelName string) *LLMSummarizer {
	return &LLMSummarizer{
		model:     model,
		modelName: modelName,
	}
}

// Summarize 把给定历史压缩为固定八章节的 Markdown 检查点。
func (s *LLMSummarizer) Summarize(
	ctx context.Context,
	request SummaryRequest,
) (SummaryResult, error) {
	if s == nil || s.model == nil {
		return SummaryResult{}, fmt.Errorf("context: summarizer model is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	messages := cloneContextMessages(request.Messages)
	messages = append(messages, domain.Message{
		Role:  domain.RoleUser,
		Parts: []domain.ContentPart{domain.TextPart{Text: CompactionInstruction}},
	})

	modelName := request.Model
	if modelName == "" {
		modelName = s.modelName
	}
	maxTokens := request.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultSummaryMaxTokens
	}
	response, err := s.model.Generate(ctx, domain.LLMRequest{
		Model:              modelName,
		InitialInstruction: request.InitialInstruction,
		Messages:           messages,
		MaxTokens:          maxTokens,
	})
	if err != nil {
		return SummaryResult{}, fmt.Errorf("context: summarize: %w", err)
	}
	if response.StopReason == domain.LLMStopReasonMaxTokens {
		return SummaryResult{}, fmt.Errorf(
			"context: summarization truncated at %d max tokens",
			maxTokens,
		)
	}

	text := contextMessageText(response.Message)
	if strings.TrimSpace(text) == "" {
		return SummaryResult{}, fmt.Errorf("context: summarization produced no text")
	}
	return SummaryResult{
		Text:  text,
		Model: modelName,
		Usage: response.Usage,
	}, nil
}

// cloneContextMessages 复制消息及其分段切片，避免摘要过程修改调用方数据。
func cloneContextMessages(messages []domain.Message) []domain.Message {
	cloned := make([]domain.Message, len(messages))
	for index, message := range messages {
		message.Parts = append([]domain.ContentPart(nil), message.Parts...)
		cloned[index] = message
	}
	return cloned
}

// contextMessageText 提取消息中所有文本分段并按顺序拼接。
func contextMessageText(message domain.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		switch value := part.(type) {
		case domain.TextPart:
			text.WriteString(value.Text)
		case *domain.TextPart:
			if value != nil {
				text.WriteString(value.Text)
			}
		}
	}
	return text.String()
}
