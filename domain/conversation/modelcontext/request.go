package modelcontext

import (
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// ModelLimits 描述某个具体模型配置的硬性限制。
//
// 这些值属于模型本身，而不是 Agent 或上下文管理器；调用方必须根据所配置的
// 提供商和模型能力解析它们。
type ModelLimits struct {
	// ContextWindow 是模型可接收的上下文窗口 token 上限。
	ContextWindow int
	// MaxOutputTokens 是单次响应允许生成的最大 token 数。
	MaxOutputTokens int
}

// HistoryRequest 描述构造可见历史所需的预算、用量锚和摘要条件。
// PromptTokens 为尚未校准的非历史开销，Envelope 变化时旧锚失效。
type HistoryRequest struct {
	Model              string
	InitialInstruction string
	Messages           []convmessage.Message
	MaxTokens          int
	ContextAnchor      ContextAnchor
	PromptTokens       int
	Envelope           string
}

// LLMUsage 记录一次模型请求的 token 用量。
type LLMUsage struct {
	// InputTokens 是本次请求的完整输入 token 数，命中缓存的前缀也算在内。
	InputTokens int
	// OutputTokens 是输出 token 数。
	OutputTokens int
	// TotalTokens 是本次请求的输入与输出 token 总数。
	TotalTokens int
	// CachedInputTokens 是从缓存读取的输入 token 数，是 InputTokens 的一部分。
	CachedInputTokens int
}

// Preparation 是为一次模型调用生成的请求投影结果。
type Preparation struct {
	// Request 是满足预算的历史与输出额度。
	Request HistoryRequest
	// Budget 是本次请求使用的完整 token 预算。
	Budget Budget
	// EstimatedInputTokens 是投影后请求的估算输入 token 数。
	EstimatedInputTokens int
	// DroppedMessages 是因预算裁剪而未进入请求的消息数。
	DroppedMessages int
	// TruncatedResults 是被截断的工具结果数量。
	TruncatedResults int
	// TruncatedBytes 是工具结果被截断的字节数。
	TruncatedBytes int
	// Compaction 在请求视图用模型检查点替代旧消息范围时非空。
	Compaction *ContextCompaction
	// CompactionError 报告可选的摘要调用失败。此时确定性投影仍然有效，
	// 调用方可以继续执行轮次。
	CompactionError error
	// Anchor 是本次请求对应的新锚候选：覆盖到当前可见历史的最后一条消息，
	// 用量由调用方在模型响应后用真实 usage 填入。为 nil 表示本次请求不该
	// 更新锚（例如发生了压缩，可见历史已经改变）。
	Anchor *ContextAnchor
}
