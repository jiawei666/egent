package goals

import (
	"context"
	"fmt"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// CreateGoalFromTool 以模型工具身份创建目标。
//
// 人类入口与工具入口共享创建行为，但资格分别判定：开新目标必须由直接人类输入
// 发起，自动续行、子 Agent 和普通报告轮都可以调工具，但不能替人开目标。
func (m *Goals) CreateGoalFromTool(
	ctx context.Context,
	request agentsession.GoalToolRequest,
	objective string,
) (*agentsession.Goal, error) {
	if !request.DirectHuman {
		return nil, fmt.Errorf(
			"%w: goal creation requires a direct human request in this turn",
			apperrors.ErrRuntimeGoalForbidden,
		)
	}
	return m.CreateGoal(ctx, request.SessionID, objective)
}

// EditGoalObjectiveFromTool 以模型工具身份替换完成标准。
//
// 改判据是会话级决定：只有直接人类输入的轮次能改，自动续行不能自己改标准。
func (m *Goals) EditGoalObjectiveFromTool(
	ctx context.Context,
	request agentsession.GoalToolRequest,
	objective string,
) (*agentsession.Goal, error) {
	if !request.DirectHuman {
		return nil, fmt.Errorf(
			"%w: goal edit requires a direct human request in this turn",
			apperrors.ErrRuntimeGoalForbidden,
		)
	}
	return m.UpdateGoalObjective(ctx, request.SessionID, objective)
}

// CompleteGoalFromTool 以模型工具身份完成当前目标。
//
// 完成可以由直接人类轮或目标续行轮发起：后者是“目标轮到上限或做完了”的
// 正常收口，普通报告轮不能替人结束目标。
func (m *Goals) CompleteGoalFromTool(
	ctx context.Context,
	request agentsession.GoalToolRequest,
) (*agentsession.Goal, error) {
	if !request.DirectHuman && request.GoalTurn == 0 {
		return nil, fmt.Errorf(
			"%w: completing a goal needs a direct human turn or the current goal turn",
			apperrors.ErrRuntimeGoalForbidden,
		)
	}
	goal, err := m.goals.Complete(ctx, request.SessionID)
	if err != nil {
		return nil, err
	}
	return &goal, nil
}

// BlockGoalFromTool 以模型工具身份把当前目标标记为阻塞。
//
// 与完成同一资格：具体阻塞条件由调用轮次给出，领域规则只管状态与原因。
func (m *Goals) BlockGoalFromTool(
	ctx context.Context,
	request agentsession.GoalToolRequest,
	reason string,
) (*agentsession.Goal, error) {
	if !request.DirectHuman && request.GoalTurn == 0 {
		return nil, fmt.Errorf(
			"%w: blocking a goal needs a direct human turn or the current goal turn",
			apperrors.ErrRuntimeGoalForbidden,
		)
	}
	goal, err := m.goals.Block(ctx, request.SessionID, reason)
	if err != nil {
		return nil, err
	}
	return &goal, nil
}
