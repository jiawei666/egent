package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// goalTurnPrompt 渲染一轮自动续行的提示词。
//
// 目标每轮重新贴一次：长任务会触发上下文压缩，最早那条需求可能已经不在
// 模型可见历史里；模型据以判断"做到哪了"的锚点必须是这一条。计划不在目标
// 里：每轮由 todo_write 重新写，这里不重复贴清单。
func goalTurnPrompt(goal domain.Goal) string {
	var builder strings.Builder
	builder.WriteString("<goal_turn>\n")
	fmt.Fprintf(&builder, "Objective: %s\n", goal.Objective)
	fmt.Fprintf(&builder, "Turn: %d/%d\n", goal.TurnsStarted, goal.MaxTurns)
	builder.WriteString(`
Continue working toward the objective in this same session. Treat the current
workspace, tool results and durable session state as authoritative; inspect
them instead of assuming earlier narration is still current. Make concrete
progress and verify the result. Before claiming completion, gather evidence
that the whole objective is achieved and call update_goal with action complete.
If work remains, leave the goal active for the next turn.
</goal_turn>`)
	return builder.String()
}

// Goal 返回会话当前的持久目标；没有目标或未接入仓储时返回 nil。
func (m *Manager) Goal(
	ctx context.Context,
	sessionID string,
) (*domain.Goal, error) {
	if m.goalRepo == nil {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}
	return m.goalRepo.Get(ctx, sessionID)
}

// PauseGoal 停止会话的自动续行，保留目标和步骤。
func (m *Manager) PauseGoal(
	ctx context.Context,
	sessionID string,
) (*domain.Goal, error) {
	return m.mutateGoal(ctx, sessionID, func(goal *domain.Goal) error {
		if goal.Status != domain.GoalActive {
			return fmt.Errorf("goal is %s, not active", goal.Status)
		}
		goal.Status = domain.GoalPaused
		return nil
	})
}

// ResumeGoal 重新开始自动续行；轮到上限或已完成的目标不能恢复。
func (m *Manager) ResumeGoal(
	ctx context.Context,
	sessionID string,
) (*domain.Goal, error) {
	return m.mutateGoal(ctx, sessionID, func(goal *domain.Goal) error {
		if goal.Status == domain.GoalCompleted {
			return fmt.Errorf("goal is already completed")
		}
		if goal.TurnsStarted >= goal.MaxTurns {
			return fmt.Errorf(
				"goal used all %d turns; clear it with /goal clear to start a new one",
				goal.MaxTurns,
			)
		}
		goal.Status = domain.GoalActive
		goal.BlockedReason = ""
		return nil
	})
}

// UpdateGoalObjective 替换会话目标的完成标准。
//
// 只动判据：状态、轮次计数和步骤清单都保持不变，改完仍然按当前状态续行。
func (m *Manager) UpdateGoalObjective(
	ctx context.Context,
	sessionID string,
	objective string,
) (*domain.Goal, error) {
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return nil, fmt.Errorf("runtime: goal objective is required")
	}
	return m.mutateGoal(ctx, sessionID, func(goal *domain.Goal) error {
		goal.Objective = objective
		return nil
	})
}

// ClearGoal 删除会话的目标。
func (m *Manager) ClearGoal(ctx context.Context, sessionID string) error {
	if m.goalRepo == nil {
		return fmt.Errorf("runtime: goal storage is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("runtime: session id is required")
	}
	if err := m.goalRepo.Delete(ctx, sessionID); err != nil {
		return err
	}
	return nil
}

// mutateGoal 读取目标、应用变更并写回；版本冲突返回仓储的过期错误。
func (m *Manager) mutateGoal(
	ctx context.Context,
	sessionID string,
	mutate func(*domain.Goal) error,
) (*domain.Goal, error) {
	if m.goalRepo == nil {
		return nil, fmt.Errorf("runtime: goal storage is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}
	goal, err := m.goalRepo.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if goal == nil {
		return nil, fmt.Errorf("%w: goal %s", apperrors.ErrStorageNotFound, sessionID)
	}
	if err := mutate(goal); err != nil {
		return nil, err
	}
	updated, err := m.goalRepo.Update(ctx, *goal)
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// startNextGoalTurn 在轮次正常结束且没有遗留人类输入时，为当前目标开下一轮。
//
// 调用方只在本轮成功时调用；判定与轮次递增全部交给 startGoalTurn。
func (m *Manager) startNextGoalTurn(handle *TurnHandle) {
	if m.isStopping() {
		return
	}
	info := handle.Info()
	if err := m.startGoalTurn(
		context.Background(),
		info.SessionID,
		info.ParentTurnID,
	); err != nil {
		slog.Warn(
			"goal continuation refused",
			"session_id", info.SessionID,
			"error", err,
		)
	}
}

// startGoalTurn 为 active 目标预留下一轮，并把目标提示交给新一轮。
//
// 目标不可续行（没有目标、已暂停、已完成或已阻塞）时直接返回 nil，这种
// 情况不算失败。仓储在构造时注入且不再变更，读取不需要加锁。
func (m *Manager) startGoalTurn(
	ctx context.Context,
	sessionID string,
	parentTurnID string,
) error {
	repo := m.goalRepo
	if repo == nil {
		return nil
	}

	// 先读一次：多数轮次根本没有目标，或者目标已经被暂停、完成、阻塞。
	// 这些情况在这里就返回，不进入后面的写路径。
	current, err := repo.Get(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("read goal: %w", err)
	}
	if current == nil || current.Status != domain.GoalActive {
		return nil
	}

	// 这里不能只用上面的读结果：读和写之间目标可能被暂停。BeginTurn 用
	// 条件更新重做一次判定并原子递增轮次，同一会话并发续行只有一个能成功。
	goal, err := repo.BeginTurn(ctx, sessionID, time.Now())
	if err != nil {
		if errors.Is(err, apperrors.ErrStorageGoalTurnLimit) {
			m.blockGoalAtLimit(ctx, repo, sessionID)
		}
		return fmt.Errorf("reserve goal turn: %w", err)
	}

	message := domain.Message{
		SessionID: sessionID,
		Role:      domain.RoleUser,
		Parts:     []domain.ContentPart{domain.TextPart{Text: goalTurnPrompt(goal)}},
		Source:    domain.MessageSource{Kind: domain.MessageSourceGoal},
	}
	if _, err := m.startTurn(ctx, StartTurnRequest{
		SessionID:    sessionID,
		ParentTurnID: parentTurnID,
		Input: domain.TurnInput{
			Messages: []domain.Message{message},
			GoalTurn: goal.TurnsStarted,
		},
	}, true); err != nil {
		return err
	}
	return nil
}

// CreateGoal 为会话建立目标，并在会话空闲时立刻开始第一轮。
//
// 目标一旦写入就要有人推动：会话空闲时直接开一轮 goal 轮次，把 objective
// 交给模型；会话正在跑轮次时不必插队，本轮结束后 startNextGoalTurn 会接上。
func (m *Manager) CreateGoal(
	ctx context.Context,
	sessionID string,
	objective string,
) (*domain.Goal, error) {
	if m.goalRepo == nil {
		return nil, fmt.Errorf("runtime: goal storage is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return nil, fmt.Errorf("runtime: goal objective is required")
	}
	existing, err := m.goalRepo.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	next := domain.Goal{
		SessionID: sessionID,
		Objective: objective,
		Status:    domain.GoalActive,
		MaxTurns:  domain.DefaultGoalMaxTurns,
		CreatedAt: now,
		UpdatedAt: now,
	}
	switch {
	case existing == nil:
		if err := m.goalRepo.Create(ctx, next); err != nil {
			return nil, err
		}
	case existing.Status == domain.GoalActive || existing.Status == domain.GoalPaused:
		// 还在推进或暂停中的目标不能被悄悄换掉，否则会丢掉已有进度。
		return nil, fmt.Errorf(
			"runtime: goal is already %s for this session; "+
				"run /goal edit to change it or /goal clear to start over",
			existing.Status,
		)
	default:
		// 已完成或已阻塞的目标已经没人推进，新目标接管这条记录：仓储每会话
		// 只留一条，不清掉旧记录新目标就永远建不起来。
		next.Revision = existing.Revision
		if _, err := m.goalRepo.Update(ctx, next); err != nil {
			return nil, err
		}
	}
	goal, err := m.goalRepo.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if err := m.startGoalTurn(ctx, sessionID, ""); err != nil {
		// 会话已有轮次在跑时不补一轮：本轮结束时续行逻辑会接上这个目标。
		if !errors.Is(err, apperrors.ErrRuntimeSessionBusy) {
			return goal, err
		}
	}
	return goal, nil
}

// blockGoalAtLimit 在轮次用尽时把目标标记为 blocked。
func (m *Manager) blockGoalAtLimit(
	ctx context.Context,
	repo domain.GoalRepository,
	sessionID string,
) {
	goal, err := repo.Get(ctx, sessionID)
	if err != nil || goal == nil {
		return
	}
	next := *goal
	next.Status = domain.GoalBlocked
	next.BlockedReason = fmt.Sprintf(
		"goal reached its configured limit of %d turns",
		next.MaxTurns,
	)
	if _, err := repo.Update(ctx, next); err != nil {
		slog.Warn(
			"block goal at turn limit failed",
			"session_id", sessionID,
			"error", err,
		)
	}
}

// isStopping 报告进程是否已经进入退出流程。
func (m *Manager) isStopping() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.stopping
}

// beginShutdown 标记退出流程开始：此后不再自动开新轮次。
func (m *Manager) beginShutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopping = true
}
