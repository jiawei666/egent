package server

import (
	"context"

	"connectrpc.com/connect"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// goalRuntime 是本服务需要的内核能力。
type GoalRuntime interface {
	// Goal 返回会话目标。
	Goal(context.Context, string) (*agentsession.Goal, error)
	// CreateGoal 建立目标。
	CreateGoal(context.Context, string, string) (*agentsession.Goal, error)
	// UpdateGoalObjective 替换完成标准。
	UpdateGoalObjective(context.Context, string, string) (*agentsession.Goal, error)
	// PauseGoal 暂停自动续行。
	PauseGoal(context.Context, string) (*agentsession.Goal, error)
	// ResumeGoal 恢复自动续行。
	ResumeGoal(context.Context, string) (*agentsession.Goal, error)
	// ClearGoal 删除目标。
	ClearGoal(context.Context, string) error
}

// GoalService 实现目标相关的协议方法。
// 每次变更由运行时按当前目标状态执行。
type GoalService struct {
	// runtime 是内核运行时能力。
	runtime GoalRuntime
}

// NewGoalService 创建目标服务。
func NewGoalService(runtime GoalRuntime) *GoalService {
	return &GoalService{runtime: runtime}
}

// 满足 Connect 生成的服务接口。
var _ egentv2connect.GoalServiceHandler = (*GoalService)(nil)

// GetGoal 返回会话目标；未设置时 goal 缺席。
func (s *GoalService) GetGoal(
	ctx context.Context,
	request *connect.Request[egentv2.GetGoalRequest],
) (*connect.Response[egentv2.GetGoalResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	goal, err := s.runtime.Goal(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.GetGoalResponse{Goal: goalMessage(goal)}), nil
}

// CreateGoal 建立目标；已推进或暂停中的目标不能被替换。
func (s *GoalService) CreateGoal(
	ctx context.Context,
	request *connect.Request[egentv2.CreateGoalRequest],
) (*connect.Response[egentv2.CreateGoalResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	goal, err := s.runtime.CreateGoal(ctx, sessionID, request.Msg.GetObjective())
	if err != nil {
		return nil, toConnectError(err)
	}
	response := &egentv2.CreateGoalResponse{Goal: goalMessage(goal)}
	// 保存目标和启动一轮是两件事：阻塞的目标只报告原因，不承诺已启动。
	if goal != nil && goal.Status == agentsession.GoalBlocked && goal.BlockedReason != "" {
		response.Continuation = &egentv2.Continuation{
			Failure: &egentv2.Failure{Message: goal.BlockedReason},
		}
	}
	return connect.NewResponse(response), nil
}

// UpdateGoalObjective 替换完成标准。
func (s *GoalService) UpdateGoalObjective(
	ctx context.Context,
	request *connect.Request[egentv2.UpdateGoalObjectiveRequest],
) (*connect.Response[egentv2.UpdateGoalObjectiveResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	goal, err := s.runtime.UpdateGoalObjective(ctx, sessionID, request.Msg.GetObjective())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.UpdateGoalObjectiveResponse{Goal: goalMessage(goal)}), nil
}

// PauseGoal 暂停自动续行。
func (s *GoalService) PauseGoal(
	ctx context.Context,
	request *connect.Request[egentv2.PauseGoalRequest],
) (*connect.Response[egentv2.PauseGoalResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	goal, err := s.runtime.PauseGoal(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.PauseGoalResponse{Goal: goalMessage(goal)}), nil
}

// ResumeGoal 恢复自动续行。
func (s *GoalService) ResumeGoal(
	ctx context.Context,
	request *connect.Request[egentv2.ResumeGoalRequest],
) (*connect.Response[egentv2.ResumeGoalResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	goal, err := s.runtime.ResumeGoal(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.ResumeGoalResponse{Goal: goalMessage(goal)}), nil
}

// ClearGoal 删除会话目标。
func (s *GoalService) ClearGoal(
	ctx context.Context,
	request *connect.Request[egentv2.ClearGoalRequest],
) (*connect.Response[egentv2.ClearGoalResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	if err := s.runtime.ClearGoal(ctx, sessionID); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.ClearGoalResponse{}), nil
}

// goalMessage 把目标翻译成协议类型。
func goalMessage(goal *agentsession.Goal) *egentv2.Goal {
	if goal == nil {
		return nil
	}
	return &egentv2.Goal{
		SessionId:     goal.SessionID,
		Objective:     goal.Objective,
		Status:        goalStatusValue(goal.Status),
		TurnsStarted:  uint32(goal.TurnsStarted),
		MaxTurns:      uint32(goal.MaxTurns),
		BlockedReason: goal.BlockedReason,
		CreatedAt:     timestamp(goal.CreatedAt),
		UpdatedAt:     timestamp(goal.UpdatedAt),
	}
}

// goalStatusValue 翻译目标状态。
func goalStatusValue(status agentsession.GoalStatus) egentv2.GoalStatus {
	switch status {
	case agentsession.GoalActive:
		return egentv2.GoalStatus_GOAL_STATUS_ACTIVE
	case agentsession.GoalPaused:
		return egentv2.GoalStatus_GOAL_STATUS_PAUSED
	case agentsession.GoalBlocked:
		return egentv2.GoalStatus_GOAL_STATUS_BLOCKED
	case agentsession.GoalCompleted:
		return egentv2.GoalStatus_GOAL_STATUS_COMPLETED
	default:
		return egentv2.GoalStatus_GOAL_STATUS_UNSPECIFIED
	}
}
