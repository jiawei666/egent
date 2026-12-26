package goals

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jiawei666/egent/application/runtime"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// Goals 处理目标变更、首轮失败补偿和自动续行。
type Goals struct {
	// goals 是目标生命周期的领域方法：读取、聚合规则与写回都在领域里。
	goals *agentsession.Goals
	// starter 使用与用户输入相同的轮次启动入口。
	starter Starter
	// isStopping 在关机时阻止自动续行。
	isStopping func() bool
}

// New 用目标领域方法与退出状态构造目标用例。
func New(goalDomain *agentsession.Goals, isStopping func() bool) *Goals {
	return &Goals{goals: goalDomain, isStopping: isStopping}
}

// SetStarter 注入轮次启动入口。
//
// 目标用例需要启动轮次，轮次用例在结算后又需要目标判定能否续行；装配时先建
// 轮次用例，再把它的启动端口注入目标用例，避免两个包互相导入。
func (m *Goals) SetStarter(starter Starter) {
	m.starter = starter
}

// goalTurnPrompt 渲染一轮自动续行的提示词。
//
// 目标每轮重新贴一次：长任务会触发上下文压缩，最早那条需求可能已经不在
// 模型可见历史里；模型据以判断"做到哪了"的锚点必须是这一条。计划不在目标
// 里：每轮由 todo_write 重新写，这里不重复贴清单。
func goalTurnPrompt(goal agentsession.Goal) string {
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
func (m *Goals) Goal(
	ctx context.Context,
	sessionID string,
) (*agentsession.Goal, error) {
	return m.goals.Get(ctx, sessionID)
}

// PauseGoal 停止会话的自动续行，保留目标和步骤。
func (m *Goals) PauseGoal(
	ctx context.Context,
	sessionID string,
) (*agentsession.Goal, error) {
	goal, err := m.goals.Pause(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return &goal, nil
}

// ResumeGoal 重新开始自动续行；轮到上限或已完成的目标不能恢复。
func (m *Goals) ResumeGoal(
	ctx context.Context,
	sessionID string,
) (*agentsession.Goal, error) {
	goal, err := m.goals.Resume(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return &goal, nil
}

// UpdateGoalObjective 替换会话目标的完成标准。
//
// 只动判据：状态、轮次计数和步骤清单都保持不变，改完仍然按当前状态续行。
func (m *Goals) UpdateGoalObjective(
	ctx context.Context,
	sessionID string,
	objective string,
) (*agentsession.Goal, error) {
	goal, err := m.goals.EditObjective(ctx, sessionID, objective)
	if err != nil {
		return nil, err
	}
	return &goal, nil
}

// ClearGoal 删除会话的目标。
func (m *Goals) ClearGoal(ctx context.Context, sessionID string) error {
	return m.goals.Clear(ctx, sessionID)
}

// StartNextTurn 在轮次正常结束且没有遗留人类输入时，为当前目标开下一轮。
//
// 调用方只在本轮成功时调用；判定与轮次递增全部交给 startGoalTurn。
func (m *Goals) StartNextTurn(handle *runtime.TurnHandle) {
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
func (m *Goals) startGoalTurn(
	ctx context.Context,
	sessionID string,
	parentTurnID string,
) error {
	// 先读一次：多数轮次根本没有目标，或者目标已经被暂停、完成、阻塞。
	// 这些情况在这里就返回，不进入后面的写路径。
	current, err := m.goals.Get(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("read goal: %w", err)
	}
	// 只判断是否还在活动：余额恰好用尽时也要走仓储的条件更新，
	// 由那次失败把目标标记为 blocked。
	if !agentsession.Attemptable(current) {
		return nil
	}

	// 额度由接受事务扣减：读和写之间目标可能被暂停，接受事务会在写事务内重做
	// 一次资格判定，同一会话并发续行只有一个能成功。
	preview := *current
	preview.TurnsStarted = current.TurnsStarted + 1
	message := convmessage.Message{
		SessionID: sessionID,
		Role:      convmessage.RoleUser,
		Parts:     []convmessage.ContentPart{convmessage.TextPart{Text: goalTurnPrompt(preview)}},
		Source:    convmessage.MessageSource{Kind: convmessage.MessageSourceGoal},
	}
	if _, err := m.starter.StartGoalTurn(ctx, StartTurnRequest{
		SessionID:    sessionID,
		ParentTurnID: parentTurnID,
		Trigger:      agentturn.TurnTriggerGoal,
		Input: agentturn.TurnInput{
			Messages: []convmessage.Message{message},
			GoalTurn: preview.TurnsStarted,
		},
	}); err != nil {
		if errors.Is(err, apperrors.ErrStorageGoalTurnLimit) {
			m.blockGoalAtLimit(ctx, sessionID)
		}
		return fmt.Errorf("start goal turn: %w", err)
	}
	return nil
}

// CreateGoal 为会话建立目标，并在会话空闲时立刻开始第一轮。
//
// 目标一旦写入就要有人推动：会话空闲时直接开一轮 goal 轮次，把 objective
// 交给模型；会话正在跑轮次时不必插队，本轮结束后 startNextGoalTurn 会接上。
// 首轮没被接受（工具未就绪、会话已关闭等）时撤掉本次写入的目标，重试才有意义；
// 已被接受则保留目标与额度，失败记在轮次上。
func (m *Goals) CreateGoal(
	ctx context.Context,
	sessionID string,
	objective string,
) (*agentsession.Goal, error) {
	goal, err := m.goals.Set(ctx, sessionID, objective, time.Now())
	if err != nil {
		return nil, err
	}
	if err := m.startGoalTurn(ctx, sessionID, ""); err != nil {
		// 会话已有轮次在跑时不补一轮：本轮结束时续行逻辑会接上这个目标。
		if errors.Is(err, apperrors.ErrRuntimeSessionBusy) {
			return &goal, nil
		}
		// 首轮没有被接受：把本次刚写入的目标删掉，否则客户端重试只会拿到
		// 「目标已存在」。接受事务一旦提交，额度与版本就是既成事实，条件
		// 删除不会命中，目标按失败保留，失败记在轮次记录上。
		return nil, m.compensateGoalCreate(ctx, sessionID, &goal, err)
	}
	return &goal, nil
}

// compensateGoalCreate 处理首轮启动失败的补偿删除，返回给调用方的错误。
//
// 只在版本仍等于本次写入后的版本时删除。删不掉但也没有报错，说明目标已经被
// 接受事务（或别的变更）改过，必须保留。删除本身失败时与原错误一起返回，
// 调用方仍能用 errors.Is 识别首轮为何没启动起来。
func (m *Goals) compensateGoalCreate(
	ctx context.Context,
	sessionID string,
	created *agentsession.Goal,
	cause error,
) error {
	if created == nil {
		return cause
	}
	deleted, err := m.goals.DeleteIfUnchanged(ctx, sessionID, created.Revision)
	if err != nil {
		slog.Warn(
			"compensate goal create failed",
			"session_id", sessionID,
			"revision", created.Revision,
			"error", err,
		)
		return errors.Join(cause, fmt.Errorf("compensate goal create: %w", err))
	}
	if !deleted {
		slog.Warn(
			"goal changed after create, kept",
			"session_id", sessionID,
			"revision", created.Revision,
		)
	}
	return cause
}

// blockGoalAtLimit 在轮次用尽时把目标标记为 blocked。
func (m *Goals) blockGoalAtLimit(ctx context.Context, sessionID string) {
	if err := m.goals.BlockAtLimit(ctx, sessionID); err != nil {
		slog.Warn(
			"block goal at turn limit failed",
			"session_id", sessionID,
			"error", err,
		)
	}
}

// Resumable 报告会话的目标是否还可能自动续行。
//
// 只做一次便宜的预读，真正的资格判断在目标续行里重新做：这里返回真不代表
// 一定能续上，返回假就一定不续。
func (m *Goals) Resumable(sessionID string) bool {
	goal, err := m.goals.Get(context.Background(), sessionID)
	if err != nil {
		slog.Warn("read goal for finish plan failed", "session_id", sessionID, "error", err)
		return false
	}
	return agentsession.Attemptable(goal)
}
