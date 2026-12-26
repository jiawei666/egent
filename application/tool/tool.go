package tool

import (
	"context"
	"encoding/json"

	agenttool "github.com/jiawei666/egent/domain/agent/tool"
)

// ToolExecutionContext 是工具调用可获得的 Runtime 身份信息。
//
// 只需要参数的工具可以忽略该值；子 Agent 启动器等依赖 Runtime 的工具用它把
// 子轮次关联到调用方。
type ToolExecutionContext struct {
	// TurnID 是当前轮次标识。
	TurnID string
	// SessionID 是当前会话标识。
	SessionID string
	// IsSubagent 表示此次调用来自子代理。
	IsSubagent bool
	// ParentTurnID 是父 Agent 轮次标识。
	ParentTurnID string
	// WorkingDirectory 是当前会话的工具根目录；为空时使用工具注册时的默认目录。
	WorkingDirectory string
	// DirectHuman 表示本轮新增输入里有直接人类消息。
	//
	// goal 续行、子 Agent 和压缩摘要都不算人类输入：它们可以驱动工作，
	// 但不能替人做会话级的决定。
	DirectHuman bool
	// GoalTurn 是当前轮次属于第几轮目标续行；0 表示不是续行轮次。
	GoalTurn int
}

// Tool 由具体工具适配器实现。
type Tool interface {
	// Definition 返回提供给模型的工具描述。
	Definition() agenttool.ToolDefinition
	// Execute 使用给定参数执行工具；实现必须响应 ctx 的取消和截止时间。
	Execute(ctx context.Context, execution ToolExecutionContext, arguments json.RawMessage) agenttool.ToolResult
	// IsConcurrencySafe 报告这次具体调用能否与同一模型步骤中的其他工具并发。
	// 该判断必须同步、无副作用且能在执行前安全调用；只有返回 true 才允许并发。
	IsConcurrencySafe(arguments json.RawMessage) bool
}
