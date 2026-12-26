package goals

import (
	"context"

	"github.com/jiawei666/egent/application/runtime"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// Starter 是目标续行启动轮次的能力，由轮次用例实现。
//
// 请求只带启动一轮需要的公开事实；目标用例不依赖轮次包的具体类型。
type Starter interface {
	// StartGoalTurn 用目标续行提示启动一轮；返回的句柄与用户输入启动的轮次相同。
	StartGoalTurn(ctx context.Context, request StartTurnRequest) (*runtime.TurnHandle, error)
}

// StartTurnRequest 是目标续行启动一轮的事实。
type StartTurnRequest struct {
	// SessionID 是续行所在会话。
	SessionID string
	// ParentTurnID 是续行的父轮次；没有时为空。
	ParentTurnID string
	// Trigger 是触发原因。
	Trigger agentturn.TurnTrigger
	// Input 是本轮新增输入：目标续行提示与目标轮次序号。
	Input agentturn.TurnInput
}
