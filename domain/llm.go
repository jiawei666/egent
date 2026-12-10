package domain

import "context"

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

// LLM 是与模型提供商无关的语言模型边界。
type LLM interface {
	// Generate 执行一次非流式模型请求。
	Generate(ctx context.Context, request LLMRequest) (LLMResponse, error)
	// Stream 执行流式请求，并在收到增量内容时调用 onDelta。
	Stream(
		ctx context.Context,
		request LLMRequest,
		onDelta LLMStreamHandler,
	) (LLMResponse, error)
}

// LLMDelta 是模型流式响应中的一次增量更新。
type LLMDelta struct {
	// Text 是本次新增的正文文本。
	Text string
	// Reasoning 是本次新增的原始推理内容。
	Reasoning string
	// ReasoningSummary 是本次新增的、可供界面展示的推理摘要。
	ReasoningSummary string
}

// LLMStreamHandler 接收模型增量输出；返回错误会终止流并向上传播。
type LLMStreamHandler func(LLMDelta) error

// LLMRequest 包含一次模型请求所需的信息。
//
// MaxTokens 可以为零，表示由具体提供商实现选择默认值。
type LLMRequest struct {
	// Model 是要调用的模型标识。
	Model string
	// InitialInstruction 是模型请求使用的基础系统指令。
	InitialInstruction string
	// RuntimeContext 是模型可见但不持久化的 user 角色运行时上下文。
	RuntimeContext string
	// Messages 是按顺序发送给模型的可见消息。
	Messages []Message
	// Tools 是本次请求允许模型调用的工具定义。
	Tools []ToolDefinition
	// WebSearch 表示是否请求提供商在服务端执行联网搜索。
	//
	// 该能力由提供商原生工具实现，不经过本地工具注册表。
	WebSearch bool
	// MaxTokens 是本次响应允许生成的最大 token 数。
	MaxTokens int
	// ContextAnchor 是上一次真实请求的用量锚，只由上下文管理器读取。
	//
	// 和 Message.Source 一样，它属于宿主侧记账信息，不序列化到提供商请求。
	ContextAnchor ContextAnchor
}

// LLMResponse 是一次模型请求的完整响应。
type LLMResponse struct {
	// ID 是提供商返回的响应标识。
	ID string
	// Message 是归一化后的助手消息；StopReason 不是 ToolCalls 时不得包含工具调用。
	Message Message
	// StopReason 表示模型停止生成的原因。
	StopReason LLMStopReason
	// Usage 是本次请求的 token 用量。
	Usage LLMUsage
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
