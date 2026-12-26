package agent

import (
	"context"

	"github.com/jiawei666/egent/application/model"
	agentloop "github.com/jiawei666/egent/domain/agent/loop"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// TurnContext 保存一次 Agent 轮次的不可变元数据。
type TurnContext struct {
	// TurnID 是当前轮次标识。
	TurnID string
	// SessionID 是当前会话标识。
	SessionID string
	// AgentType 是执行轮次的 Agent 类型。
	AgentType agentsession.AgentType
	// ParentTurnID 是父 Agent 轮次标识。
	ParentTurnID string
	// TurnSequence 是当前轮次在会话内的单调递增序号。
	TurnSequence uint64
	// WorkingDirectory 是当前会话的工作目录，供工具解析相对路径。
	WorkingDirectory string
	// GoalTurn 是当前轮次属于第几轮目标续行；0 表示普通轮次。
	GoalTurn int
	// DirectHuman 表示本轮新增输入里有直接人类消息。
	DirectHuman bool
}

// TurnFunc 是一层中间件可包装的轮次执行函数。
type TurnFunc func(
	ctx context.Context,
	turnContext *TurnContext,
	input agentturn.TurnInput,
) (agentturn.TurnResult, error)

// ModelFunc 是一层中间件可包装的模型调用函数。
type ModelFunc func(
	ctx context.Context,
	request agentmodel.LLMRequest,
	onDelta model.LLMStreamHandler,
) (model.LLMResponse, error)

// ToolFunc 是一层中间件可包装的工具调用函数。
type ToolFunc func(
	ctx context.Context,
	call convmessage.ToolCallPart,
) agenttool.ToolResult

// StepResult 描述一次 ReAct 步骤结束后的控制流和最终结果。
type StepResult = agentloop.StepResult

// StepFunc 是一层中间件可包装的 ReAct 步骤执行函数。
type StepFunc func(
	ctx context.Context,
	turnContext *TurnContext,
	stepIndex int,
) (StepResult, error)

// Middleware 包装一次 Agent 轮次中的轮次、步骤、模型调用和工具调用。
//
// 中间件按注册顺序应用：最先注册的中间件位于最外层。WrapStep 每次 ReAct
// 步骤调用一次，并包裹该步骤内的模型调用和工具调用；向步骤函数传播派生的
// context 可让后续模型和工具调用成为其子节点。模型步骤包含可并发的工具调用
// 时，WrapTool 可能被并发调用。
type Middleware interface {
	// WrapTurn 包装轮次执行函数。
	WrapTurn(next TurnFunc) TurnFunc
	// WrapStep 包装单个 ReAct 步骤执行函数。
	WrapStep(next StepFunc) StepFunc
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

// WrapStep 原样返回步骤执行函数。
func (BaseMiddleware) WrapStep(next StepFunc) StepFunc {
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
