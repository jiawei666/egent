package domain

// TurnInput is the initial conversation state for one agent turn.
type TurnInput struct {
	Messages []Message
}

// TurnResult is the successful terminal output of one agent turn.
type TurnResult struct {
	Message Message
	Usage   LLMUsage
}
