package session

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Goals 是目标生命周期的领域方法。
//
// 目标由会话聚合管理，一个会话最多一个。每个方法自己完成「读取目标 → 应用
// 会话聚合的规则 → 写回」，应用层只决定什么时候触发以及如何处理跨聚合编排。
type Goals struct {
	// store 是目标的持久化端口。
	store GoalStore
	// sessions 用来在建立目标前读会话关闭状态；没有注入时按开放会话处理。
	sessions SessionStore
}

// NewGoals 用目标仓储端口构造目标领域方法。sessions 可以为空。
func NewGoals(store GoalStore, sessions SessionStore) *Goals {
	return &Goals{store: store, sessions: sessions}
}

// Get 返回会话当前的持久目标；没有目标或未接入仓储时返回 nil。
func (g *Goals) Get(ctx context.Context, sessionID string) (*Goal, error) {
	if g == nil || g.store == nil {
		return nil, nil
	}
	ctx, sessionID, err := goalRequest(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return g.store.Get(ctx, sessionID)
}

// Pause 停止自动续行，保留目标和已经用掉的额度。
func (g *Goals) Pause(ctx context.Context, sessionID string) (Goal, error) {
	return g.mutate(ctx, sessionID, Session.PauseGoal)
}

// Resume 重新开始自动续行；额度用尽或已完成的目标不能恢复。
func (g *Goals) Resume(ctx context.Context, sessionID string) (Goal, error) {
	return g.mutate(ctx, sessionID, Session.ResumeGoal)
}

// EditObjective 替换完成标准，状态、额度与阻塞原因保持不变。
func (g *Goals) EditObjective(ctx context.Context, sessionID, objective string) (Goal, error) {
	return g.mutate(ctx, sessionID, func(s Session) (Goal, error) {
		return s.EditGoalObjective(objective)
	})
}

// Complete 把目标标记为完成。
func (g *Goals) Complete(ctx context.Context, sessionID string) (Goal, error) {
	return g.mutate(ctx, sessionID, Session.CompleteGoal)
}

// Block 把活动目标标记为阻塞，必须给出具体原因。
func (g *Goals) Block(ctx context.Context, sessionID, reason string) (Goal, error) {
	return g.mutate(ctx, sessionID, func(s Session) (Goal, error) {
		return s.BlockGoal(reason)
	})
}

// Clear 删除会话的目标。
func (g *Goals) Clear(ctx context.Context, sessionID string) error {
	ctx, sessionID, err := g.request(ctx, sessionID)
	if err != nil {
		return err
	}
	return g.store.Delete(ctx, sessionID)
}

// Set 为会话建立目标：读会话关闭状态和已有目标，按聚合规则生成新目标，
// 没有目标时创建，已有目标时按版本替换，最后读回落库后的事实。
func (g *Goals) Set(
	ctx context.Context,
	sessionID string,
	objective string,
	now time.Time,
) (Goal, error) {
	ctx, sessionID, err := g.request(ctx, sessionID)
	if err != nil {
		return Goal{}, err
	}
	session := Session{ID: sessionID}
	if g.sessions != nil {
		stored, err := g.sessions.Get(ctx, sessionID)
		if err != nil {
			return Goal{}, err
		}
		if stored != nil {
			session.ClosedAt = stored.ClosedAt
		}
	}
	existing, err := g.store.Get(ctx, sessionID)
	if err != nil {
		return Goal{}, err
	}
	session.Goal = existing
	next, err := session.SetGoal(objective, now)
	if err != nil {
		return Goal{}, err
	}
	if existing == nil {
		if err := g.store.Create(ctx, next); err != nil {
			return Goal{}, err
		}
	} else if _, err := g.store.Update(ctx, next); err != nil {
		return Goal{}, err
	}
	stored, err := g.store.Get(ctx, sessionID)
	if err != nil {
		return Goal{}, err
	}
	if stored == nil {
		return Goal{}, fmt.Errorf("runtime: goal %s missing after write", sessionID)
	}
	return *stored, nil
}

// DeleteIfUnchanged 删除版本仍等于 revision 的目标，报告是否真的删掉了。
//
// 首轮没有被接受时靠它撤掉刚写入的目标：只有当记录仍是本次刚写的那条才删得掉。
func (g *Goals) DeleteIfUnchanged(ctx context.Context, sessionID string, revision int64) (bool, error) {
	ctx, sessionID, err := g.request(ctx, sessionID)
	if err != nil {
		return false, err
	}
	return g.store.DeleteIfRevision(ctx, sessionID, revision)
}

// BlockAtLimit 在续行额度用尽时把目标标记为阻塞，记下上限原因。
//
// 额度恰好用尽不算失败，但下一次续行开不起来，目标必须停在等人处理的状态，
// 否则它会一直显示为可续行的活动目标。
func (g *Goals) BlockAtLimit(ctx context.Context, sessionID string) error {
	ctx, sessionID, err := g.request(ctx, sessionID)
	if err != nil {
		return err
	}
	goal, err := g.store.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	if goal == nil {
		return nil
	}
	next := BlockAtTurnLimit(*goal, goal.MaxTurns)
	_, err = g.store.Update(ctx, next)
	return err
}

// mutate 读取目标、应用聚合规则并写回；版本冲突返回仓储的过期错误。
func (g *Goals) mutate(
	ctx context.Context,
	sessionID string,
	rule func(Session) (Goal, error),
) (Goal, error) {
	ctx, sessionID, err := g.request(ctx, sessionID)
	if err != nil {
		return Goal{}, err
	}
	goal, err := g.store.Get(ctx, sessionID)
	if err != nil {
		return Goal{}, err
	}
	next, err := rule(Session{ID: sessionID, Goal: goal})
	if err != nil {
		return Goal{}, err
	}
	return g.store.Update(ctx, next)
}

// request 校验目标仓储已经接入，并规范化请求。
func (g *Goals) request(ctx context.Context, sessionID string) (context.Context, string, error) {
	if g == nil || g.store == nil {
		return ctx, "", fmt.Errorf("runtime: goal storage is not configured")
	}
	return goalRequest(ctx, sessionID)
}

// goalRequest 规范化目标用例的上下文和会话标识。
func goalRequest(ctx context.Context, sessionID string) (context.Context, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return ctx, "", err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ctx, "", fmt.Errorf("runtime: session id is required")
	}
	return ctx, sessionID, nil
}
