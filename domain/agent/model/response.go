package model

// LLMDelta 是模型流式响应中的一次增量更新。
type LLMDelta struct {
	// Text 是本次新增的正文文本。
	Text string
	// Reasoning 是本次新增的原始推理内容。
	Reasoning string
	// ReasoningSummary 是本次新增的、可供界面展示的推理摘要。
	ReasoningSummary string
}

// LLMStopReason 表示模型完成响应的原因。
type LLMStopReason string

const (
	// LLMStopReasonEndTurn 表示模型正常结束本轮输出。
	LLMStopReasonEndTurn LLMStopReason = "end_turn"
	// LLMStopReasonToolCalls 表示模型请求调用工具。
	LLMStopReasonToolCalls LLMStopReason = "tool_calls"
	// LLMStopReasonMaxTokens 表示输出因达到 token 上限而停止。
	LLMStopReasonMaxTokens LLMStopReason = "max_tokens"
	// LLMStopReasonStopSequence 表示输出命中了停止序列。
	LLMStopReasonStopSequence LLMStopReason = "stop_sequence"
	// LLMStopReasonRefusal 表示模型拒绝继续生成。
	LLMStopReasonRefusal LLMStopReason = "refusal"
	// LLMStopReasonInvalidOutput 表示响应已返回，但工具参数无法安全归一化。
	LLMStopReasonInvalidOutput LLMStopReason = "invalid_output"
	// LLMStopReasonPause 表示模型暂停生成。
	LLMStopReasonPause LLMStopReason = "pause"
	// LLMStopReasonOther 表示提供商返回了无法归类的停止原因。
	LLMStopReasonOther LLMStopReason = "other"
)
