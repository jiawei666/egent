package session

import (
	"fmt"
	"strings"
	"time"

	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// GoalStatus 是 goal 的生命周期状态。
type GoalStatus string

const (
	// GoalActive 表示目标进行中，允许自动续行。
	GoalActive GoalStatus = "active"
	// GoalPaused 表示目标被暂停，自动续行停止但状态保留。
	GoalPaused GoalStatus = "paused"
	// GoalBlocked 表示目标因具体阻塞条件停止，等待人处理。
	GoalBlocked GoalStatus = "blocked"
	// GoalCompleted 表示目标已经达成。
	GoalCompleted GoalStatus = "completed"
)

// DefaultGoalMaxTurns 是新建目标默认允许的续行轮数。
//
// 上限按轮次而不是步数计量：单轮的失控由 Agent 的步数硬停兜住，这里只约束
// 跨轮总量，避免一个目标无人值守地跑一整天。
const DefaultGoalMaxTurns = 64

// Goal 是一个跨轮次持续存在的完成目标。
//
// 一个会话最多保留一个 goal。Revision 在每次成功变更后递增，调用方的变更
// 必须携带读到的 Revision，用来拒绝基于陈旧视图的覆盖。
//
// 目标只描述"要达成什么"：计划与进度不在目标里，而在轮次清单
// （TurnPlan）和工作区现状里。
type Goal struct {
	// SessionID 是 goal 所属会话的标识。
	SessionID string
	// Objective 是完成标准，续行时逐字注入模型上下文。
	Objective string
	// Status 是当前生命周期状态。
	Status GoalStatus
	// TurnsStarted 是已经开始的续行轮数。
	TurnsStarted int
	// MaxTurns 是允许的最大续行轮数。
	MaxTurns int
	// BlockedReason 是阻塞原因，仅在 Status 为 GoalBlocked 时非空。
	BlockedReason string
	// Revision 是乐观并发版本，从 1 开始。
	Revision int64
	// CreatedAt 是 goal 创建时间。
	CreatedAt time.Time
	// UpdatedAt 是 goal 最后变更时间。
	UpdatedAt time.Time
}

// GoalToolRequest 是模型工具发起目标变更时携带的调用方事实。
//
// 权限由内核按本轮真实事实判定：工具只能把执行上下文里的会话、是否直接人类
// 输入和目标续行序号带进来，不能替模型声明“这是人类直接要求的”。
type GoalToolRequest struct {
	// SessionID 是目标所属会话。
	SessionID string
	// DirectHuman 表示本轮存在直接人类输入。
	DirectHuman bool
	// GoalTurn 是本轮的目标续行序号；普通轮次为 0。
	GoalTurn int
}

// currentGoal 返回本会话的目标副本，版本更新前不会改写已加载的目标。
func (s Session) currentGoal() (Goal, error) {
	if s.Goal == nil || s.Goal.SessionID != s.ID {
		return Goal{}, fmt.Errorf("%w: goal %s", apperrors.ErrStorageNotFound, s.ID)
	}
	return *s.Goal, nil
}

// PauseGoal 返回暂停后的目标；只有活动目标可以暂停。
func (s Session) PauseGoal() (Goal, error) {
	goal, err := s.currentGoal()
	if err != nil {
		return Goal{}, err
	}
	if goal.Status != GoalActive {
		return Goal{}, fmt.Errorf("goal is %s, not active", goal.Status)
	}
	goal.Status = GoalPaused
	return goal, nil
}

// ResumeGoal 返回恢复后的目标。
//
// 已完成或额度用尽的目标不能再自动推进；恢复时清空阻塞原因，已经用掉的额度
// 不清零——续行额度按接受过的轮次计，不因暂停或阻塞退还。
func (s Session) ResumeGoal() (Goal, error) {
	goal, err := s.currentGoal()
	if err != nil {
		return Goal{}, err
	}
	if goal.Status == GoalCompleted {
		return Goal{}, fmt.Errorf("goal is already completed")
	}
	if goal.TurnsStarted >= goal.MaxTurns {
		return Goal{}, fmt.Errorf(
			"goal used all %d turns; clear it with /goal clear to start a new one",
			goal.MaxTurns,
		)
	}
	goal.Status = GoalActive
	goal.BlockedReason = ""
	return goal, nil
}

// EditGoalObjective 返回替换完成标准后的目标。
//
// 编辑只动判据：状态、已用额度和阻塞原因都保持不变，改完仍按当前状态续行。
func (s Session) EditGoalObjective(objective string) (Goal, error) {
	goal, err := s.currentGoal()
	if err != nil {
		return Goal{}, err
	}
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return Goal{}, fmt.Errorf("runtime: goal objective is required")
	}
	goal.Objective = objective
	return goal, nil
}

// CompleteGoal 返回完成后的目标；已经完成的目标不能重复完成。
func (s Session) CompleteGoal() (Goal, error) {
	goal, err := s.currentGoal()
	if err != nil {
		return Goal{}, err
	}
	if goal.Status == GoalCompleted {
		return Goal{}, fmt.Errorf("goal is already completed")
	}
	goal.Status = GoalCompleted
	return goal, nil
}

// BlockGoal 返回阻塞后的目标：只允许活动目标，且必须给出具体原因。
//
// 原因先校验：空原因没有信息量，先报它比先报状态更能让模型改对参数。
func (s Session) BlockGoal(reason string) (Goal, error) {
	goal, err := s.currentGoal()
	if err != nil {
		return Goal{}, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Goal{}, fmt.Errorf("blocked requires a non-empty blocked_reason")
	}
	if goal.Status != GoalActive {
		return Goal{}, fmt.Errorf("cannot block a goal in status %s", goal.Status)
	}
	goal.Status = GoalBlocked
	goal.BlockedReason = reason
	return goal, nil
}

// Attemptable 报告是否值得为这个目标尝试预留下一轮：它必须存在且仍在活动。
//
// 它不管余额：额度恰好用尽的活动目标仍要走到仓储的条件更新，由那次失败把目标
// 标记为 blocked 并记下原因，否则用尽额度的目标会一直停在 active。
func Attemptable(goal *Goal) bool {
	return goal != nil && goal.Status == GoalActive
}

// SetGoal 为本会话创建目标。活动或暂停的目标只能编辑，替换终态目标时沿用版本。
func (s Session) SetGoal(objective string, now time.Time) (Goal, error) {
	if !s.IsOpen() {
		return Goal{}, apperrors.ErrRuntimeSessionClosed
	}
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return Goal{}, fmt.Errorf("runtime: goal objective is required")
	}
	fresh := Goal{SessionID: s.ID, Objective: objective, Status: GoalActive, MaxTurns: DefaultGoalMaxTurns, CreatedAt: now, UpdatedAt: now}
	existing := s.Goal
	if existing != nil && existing.SessionID != s.ID {
		return Goal{}, apperrors.ErrStorageNotFound
	}
	if existing == nil {
		return fresh, nil
	}
	if existing.Status == GoalActive || existing.Status == GoalPaused {
		return Goal{}, fmt.Errorf(
			"%w: it is %s; run /goal edit to change it or /goal clear to start over",
			apperrors.ErrRuntimeGoalInProgress,
			existing.Status,
		)
	}
	fresh.Revision = existing.Revision
	fresh.BlockedReason = ""
	return fresh, nil
}

// BlockAtTurnLimit 返回额度用尽后的目标：状态改为 blocked 并记下上限原因。
//
// 这是轮次收尾时的确定性回写：额度恰好用尽不算失败，但下一次续行开不起来，
// 必须让目标停在“等人处理”的状态，否则它会一直显示为可续行的 active。
func BlockAtTurnLimit(goal Goal, maxTurns int) Goal {
	goal.Status = GoalBlocked
	goal.BlockedReason = fmt.Sprintf(
		"goal reached its configured limit of %d turns",
		maxTurns,
	)
	return goal
}

// AcceptGoalTurn 返回为目标续行扣减一次额度后的目标。
//
// 额度只在这里递增：接受事务失败时整体回滚，目标不会出现“扣了但没跑”的额度。
// 额度恰好用尽的最后一次仍然接受；已经用完时报 ErrStorageGoalTurnLimit，调用方
// 据此把目标标记为 blocked。
func (s Session) AcceptGoalTurn() (Goal, error) {
	if !s.IsOpen() {
		return Goal{}, fmt.Errorf("%w: session %s", apperrors.ErrRuntimeSessionClosed, s.ID)
	}
	goal := s.Goal
	if goal == nil {
		return Goal{}, fmt.Errorf("%w: session has no goal", apperrors.ErrStorageNotFound)
	}
	if goal.SessionID != s.ID {
		return Goal{}, fmt.Errorf("%w: goal %s", apperrors.ErrStorageNotFound, s.ID)
	}
	if goal.Status != GoalActive {
		return Goal{}, fmt.Errorf(
			"%w: goal status is %s",
			apperrors.ErrRuntimeGoalInProgress,
			goal.Status,
		)
	}
	if goal.TurnsStarted >= goal.MaxTurns {
		return Goal{}, fmt.Errorf(
			"%w: goal used %d of %d turns",
			apperrors.ErrStorageGoalTurnLimit,
			goal.TurnsStarted,
			goal.MaxTurns,
		)
	}
	next := *goal
	next.TurnsStarted++
	next.Revision = goal.Revision + 1
	return next, nil
}
