package agent

import (
	"context"

	"github.com/jiawei666/egent/domain"
)

// TurnContext 保存一次 Agent 轮次的不可变元数据。
type TurnContext struct {
	// TurnID 是当前轮次标识。
	TurnID string
	// SessionID 是当前会话标识。
	SessionID string
	// AgentName 是执行轮次的 Agent 名称。
	AgentName string
	// ParentTurnID 是父 Agent 轮次标识。
	ParentTurnID string
	// TurnSequence 是当前轮次在会话内的单调递增序号。
	TurnSequence uint64
}

// TurnFunc 是一层中间件可包装的轮次执行函数。
type TurnFunc func(
	ctx context.Context,
	turnContext *TurnContext,
	input domain.TurnInput,
) (domain.TurnResult, error)

// ModelFunc 是一层中间件可包装的模型调用函数。
type ModelFunc func(
	ctx context.Context,
	request domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error)

// ToolFunc 是一层中间件可包装的工具调用函数。
type ToolFunc func(
	ctx context.Context,
	call domain.ToolCallPart,
) domain.ToolResult

// Middleware 包装一次 Agent 轮次中的轮次、模型调用和工具调用。
//
// 中间件按注册顺序应用：最先注册的中间件位于最外层。模型步骤包含可并发的
// 工具调用时，WrapTool 可能被并发调用。
type Middleware interface {
	// WrapTurn 包装轮次执行函数。
	WrapTurn(next TurnFunc) TurnFunc
	// WrapModel 包装模型调用函数。
	WrapModel(next ModelFunc) ModelFunc
	// WrapTool 包装工具调用函数。
	WrapTool(next ToolFunc) ToolFunc
}

// BaseMiddleware 是空操作的中间件基类，可按需嵌入并覆盖单个钩子。
type BaseMiddleware struct{}

// WrapTurn 原样返回轮次函数。
func (BaseMiddleware) WrapTurn(next TurnFunc) TurnFunc {
	return next
}

// WrapModel 原样返回模型调用函数。
func (BaseMiddleware) WrapModel(next ModelFunc) ModelFunc {
	return next
}

// WrapTool 原样返回工具调用函数。
func (BaseMiddleware) WrapTool(next ToolFunc) ToolFunc {
	return next
}

// wrapTurn 按逆序组合轮次中间件，使首个中间件位于最外层。
func wrapTurn(middlewares []Middleware, next TurnFunc) TurnFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapTurn(next)
	}
	return next
}

// wrapModel 按逆序组合模型中间件，使首个中间件位于最外层。
func wrapModel(middlewares []Middleware, next ModelFunc) ModelFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapModel(next)
	}
	return next
}

// wrapTool 按逆序组合工具中间件，使首个中间件位于最外层。
func wrapTool(middlewares []Middleware, next ToolFunc) ToolFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapTool(next)
	}
	return next
}
