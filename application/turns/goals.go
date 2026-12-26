package turns

import (
	"context"

	"github.com/jiawei666/egent/application/goals"
	"github.com/jiawei666/egent/application/runtime"
)

// StartGoalTurn 实现目标用例的启动端口，把目标续行请求转成轮次启动。
func (m *Turns) StartGoalTurn(
	ctx context.Context,
	request goals.StartTurnRequest,
) (*runtime.TurnHandle, error) {
	return m.StartTurn(ctx, StartTurnRequest{
		SessionID:    request.SessionID,
		ParentTurnID: request.ParentTurnID,
		Trigger:      request.Trigger,
		Input:        request.Input,
	})
}
