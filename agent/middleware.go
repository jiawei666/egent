package agent

import (
	"context"

	"github.com/jiawei666/egent/domain"
)

// TurnContext contains immutable metadata for one agent turn.
type TurnContext struct {
	TurnID    string
	SessionID string
	AgentName string
}

type TurnFunc func(
	ctx context.Context,
	turnContext *TurnContext,
	input domain.TurnInput,
) (domain.TurnResult, error)

type ModelFunc func(
	ctx context.Context,
	request domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error)

type ToolFunc func(
	ctx context.Context,
	call domain.ToolCallPart,
) domain.ToolResult

// Middleware wraps one agent's turn, model calls, and tool calls.
//
// Middlewares are applied in registration order: the first registered
// middleware is the outermost wrapper.
type Middleware interface {
	WrapTurn(next TurnFunc) TurnFunc
	WrapModel(next ModelFunc) ModelFunc
	WrapTool(next ToolFunc) ToolFunc
}

// BaseMiddleware is a no-op middleware that can be embedded selectively.
type BaseMiddleware struct{}

func (BaseMiddleware) WrapTurn(next TurnFunc) TurnFunc {
	return next
}

func (BaseMiddleware) WrapModel(next ModelFunc) ModelFunc {
	return next
}

func (BaseMiddleware) WrapTool(next ToolFunc) ToolFunc {
	return next
}

func wrapTurn(middlewares []Middleware, next TurnFunc) TurnFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapTurn(next)
	}
	return next
}

func wrapModel(middlewares []Middleware, next ModelFunc) ModelFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapModel(next)
	}
	return next
}

func wrapTool(middlewares []Middleware, next ToolFunc) ToolFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapTool(next)
	}
	return next
}
