package domain

import "time"

type TurnEventType string

const (
	EventTurnStarted    TurnEventType = "turn_started"
	EventStepStarted    TurnEventType = "step_started"
	EventModelDelta     TurnEventType = "model_delta"
	EventModelCompleted TurnEventType = "model_completed"
	EventToolStarted    TurnEventType = "tool_started"
	EventToolCompleted  TurnEventType = "tool_completed"
	EventStepCompleted  TurnEventType = "step_completed"
	EventStepFailed     TurnEventType = "step_failed"
	EventTurnCompleted  TurnEventType = "turn_completed"
	EventTurnFailed     TurnEventType = "turn_failed"
)

// TurnEvent is one item in an agent turn event stream.
type TurnEvent struct {
	Type   TurnEventType
	TurnID string
	// StepIndex is 1-based within the turn and zero for turn-level events.
	StepIndex  int
	Sequence   uint64
	OccurredAt time.Time

	Delta      *LLMDelta
	Message    *Message
	ToolCall   *ToolCallPart
	ToolResult *ToolResult
	Result     *TurnResult
	Err        error
}
