package domain

import "context"

// LLM is a provider-neutral language model boundary.
type LLM interface {
	Generate(ctx context.Context, request LLMRequest) (LLMResponse, error)
	Stream(
		ctx context.Context,
		request LLMRequest,
		onDelta LLMStreamHandler,
	) (LLMResponse, error)
}

// LLMDelta is one incremental update emitted while a model response is streaming.
type LLMDelta struct {
	Text      string
	Reasoning string
}

// LLMStreamHandler receives incremental model output. Returning an error stops
// the stream and propagates that error to the caller.
type LLMStreamHandler func(LLMDelta) error

// LLMRequest contains the information needed for one model turn.
//
// MaxTokens may be zero to let the provider implementation choose its default.
type LLMRequest struct {
	Model              string
	InitialInstruction string
	Messages           []Message
	Tools              []ToolDefinition
	MaxTokens          int
}

// LLMResponse is the model's complete response for one turn.
type LLMResponse struct {
	ID         string
	Message    Message
	StopReason LLMStopReason
	Usage      LLMUsage
}

type LLMStopReason string

const (
	LLMStopReasonEndTurn      LLMStopReason = "end_turn"
	LLMStopReasonToolCalls    LLMStopReason = "tool_calls"
	LLMStopReasonMaxTokens    LLMStopReason = "max_tokens"
	LLMStopReasonStopSequence LLMStopReason = "stop_sequence"
	LLMStopReasonRefusal      LLMStopReason = "refusal"
	LLMStopReasonPause        LLMStopReason = "pause"
	LLMStopReasonOther        LLMStopReason = "other"
)

type LLMUsage struct {
	InputTokens       int
	OutputTokens      int
	TotalTokens       int
	CachedInputTokens int
}
