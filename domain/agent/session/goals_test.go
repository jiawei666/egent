package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// goalFake 是目标仓储的内存替身：按版本条件更新，记录被写回的原因。
type goalFake struct {
	goal    *Goal
	created int
	updated int
	deleted int
}

func (f *goalFake) Get(context.Context, string) (*Goal, error) {
	if f.goal == nil {
		return nil, nil
	}
	copied := *f.goal
	return &copied, nil
}

func (f *goalFake) Create(_ context.Context, goal Goal) error {
	if f.goal != nil {
		return apperrors.ErrStorageGoalExists
	}
	goal.Revision = 1
	f.goal = &goal
	f.created++
	return nil
}

func (f *goalFake) Update(_ context.Context, goal Goal) (Goal, error) {
	if f.goal == nil || f.goal.Revision != goal.Revision {
		return Goal{}, apperrors.ErrStorageGoalStale
	}
	goal.Revision++
	f.goal = &goal
	f.updated++
	return goal, nil
}

func (f *goalFake) Delete(_ context.Context, _ string) error {
	f.goal = nil
	f.deleted++
	return nil
}

func (f *goalFake) DeleteIfRevision(_ context.Context, sessionID string, revision int64) (bool, error) {
	if f.goal == nil || f.goal.SessionID != sessionID || f.goal.Revision != revision {
		return false, nil
	}
	f.goal = nil
	f.deleted++
	return true, nil
}

// sessionFake 只提供目标建立前要读的会话状态。
type sessionFake struct {
	session Session
}

func (f *sessionFake) Create(context.Context, *Session) error { return nil }

func (f *sessionFake) Get(context.Context, string) (*Session, error) {
	copied := f.session
	return &copied, nil
}

func (f *sessionFake) List(context.Context, int) ([]Session, error) { return nil, nil }

func (f *sessionFake) ListChildren(context.Context, string) ([]Session, error) {
	return nil, nil
}

func (f *sessionFake) Close(context.Context, string, time.Time) error { return nil }

func (f *sessionFake) NextTurnSequence(context.Context, string) (uint64, error) {
	return 0, nil
}

func (f *sessionFake) SaveContextAnchor(context.Context, string, modelcontext.ContextAnchor) error {
	return nil
}

func Test目标领域方法自己完成读取判定与写回(t *testing.T) {
	store := &goalFake{}
	goals := NewGoals(store, nil)
	ctx := context.Background()

	created, err := goals.Set(ctx, "session", "检查", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if store.created != 1 || created.Status != GoalActive || created.Revision != 1 {
		t.Fatalf("建立目标得到 %+v，创建 %d 次", created, store.created)
	}

	paused, err := goals.Pause(ctx, "session")
	if err != nil {
		t.Fatal(err)
	}
	if paused.Status != GoalPaused || store.updated != 1 {
		t.Fatalf("暂停得到 %+v，写回 %d 次", paused, store.updated)
	}

	// 规则拒绝时不写回：暂停中的目标不能再暂停。
	if _, err := goals.Pause(ctx, "session"); err == nil {
		t.Fatal("暂停中的目标不应重复暂停")
	}
	if store.updated != 1 {
		t.Fatalf("规则拒绝后仍然写回，次数 %d", store.updated)
	}

	resumed, err := goals.Resume(ctx, "session")
	if err != nil || resumed.Status != GoalActive {
		t.Fatalf("恢复得到 %+v, %v", resumed, err)
	}

	// 版本已经递增，用旧版本补偿删除不应命中。
	if deleted, err := goals.DeleteIfUnchanged(ctx, "session", 1); err != nil || deleted {
		t.Fatalf("旧版本条件删除得到 %v, %v", deleted, err)
	}
	if deleted, err := goals.DeleteIfUnchanged(ctx, "session", resumed.Revision); err != nil || !deleted {
		t.Fatalf("当前版本条件删除得到 %v, %v", deleted, err)
	}
	if store.goal != nil {
		t.Fatal("条件删除后目标仍然存在")
	}
}

func Test目标额度用尽时由领域标记阻塞(t *testing.T) {
	store := &goalFake{goal: &Goal{SessionID: "session", Objective: "检查", Status: GoalActive, MaxTurns: 2, TurnsStarted: 2, Revision: 3}}
	goals := NewGoals(store, nil)
	if err := goals.BlockAtLimit(context.Background(), "session"); err != nil {
		t.Fatal(err)
	}
	if store.goal.Status != GoalBlocked || store.goal.BlockedReason == "" {
		t.Fatalf("额度用尽后得到 %+v", store.goal)
	}
}

func Test关闭的会话不能建立目标(t *testing.T) {
	store := &goalFake{}
	sessions := &sessionFake{session: Session{ID: "session", ClosedAt: time.Now()}}
	goals := NewGoals(store, sessions)
	if _, err := goals.Set(context.Background(), "session", "检查", time.Now()); !errors.Is(err, apperrors.ErrRuntimeSessionClosed) {
		t.Fatalf("关闭会话建立目标得到 %v", err)
	}
	if store.created != 0 {
		t.Fatal("规则拒绝后仍然写入目标")
	}
}

func Test未接入仓储时目标领域方法保持原行为(t *testing.T) {
	goals := NewGoals(nil, nil)
	if goal, err := goals.Get(context.Background(), "session"); goal != nil || err != nil {
		t.Fatalf("没有仓储时读取目标得到 %+v, %v", goal, err)
	}
	if _, err := goals.Pause(context.Background(), "session"); err == nil {
		t.Fatal("没有仓储时暂停目标应当报错")
	}
}
