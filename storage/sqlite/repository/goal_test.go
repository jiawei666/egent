package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TestGoalStoreCreateAndGet 验证创建后能按会话读回同一个 goal。
func TestGoalStoreCreateAndGet(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewGoalStore(db, time.UTC)
	ctx := context.Background()
	now := time.Now()

	if err := store.Create(ctx, domain.Goal{
		SessionID: "session-1",
		Objective: "补齐测试并跑通 CI",
		Status:    domain.GoalActive,
		MaxTurns:  20,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	goal, err := store.Get(ctx, "session-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if goal == nil {
		t.Fatal("Get() = nil, want goal")
	}
	if goal.Objective != "补齐测试并跑通 CI" || goal.Status != domain.GoalActive {
		t.Fatalf("Get() = %+v, want active goal", goal)
	}
	if goal.Revision != 1 {
		t.Fatalf("Revision = %d, want 1", goal.Revision)
	}

	missing, err := store.Get(ctx, "session-missing")
	if err != nil {
		t.Fatalf("Get(missing) error = %v", err)
	}
	if missing != nil {
		t.Fatalf("Get(missing) = %+v, want nil", missing)
	}
}

// TestGoalStoreRejectsSecondGoal 验证一个会话最多一个 goal。
func TestGoalStoreRejectsSecondGoal(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewGoalStore(db, time.UTC)
	ctx := context.Background()
	goal := domain.Goal{
		SessionID: "session-1",
		Objective: "first",
		Status:    domain.GoalActive,
		MaxTurns:  10,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	if err := store.Create(ctx, goal); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	err := store.Create(ctx, goal)
	if !errors.Is(err, apperrors.ErrStorageGoalExists) {
		t.Fatalf("Create(second) error = %v, want ErrStorageGoalExists", err)
	}
}

// TestGoalStoreUpdateUsesRevision 验证更新以 revision 为条件并递增版本。
func TestGoalStoreUpdateUsesRevision(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewGoalStore(db, time.UTC)
	ctx := context.Background()
	if err := store.Create(ctx, domain.Goal{
		SessionID: "session-1",
		Objective: "first",
		Status:    domain.GoalActive,
		MaxTurns:  10,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	goal, err := store.Get(ctx, "session-1")
	if err != nil || goal == nil {
		t.Fatalf("Get() = %+v, %v", goal, err)
	}

	goal.Objective = "second"
	updated, err := store.Update(ctx, *goal)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Revision != 2 || updated.Objective != "second" {
		t.Fatalf("Update() = %+v, want revision 2 objective second", updated)
	}

	stale := *goal
	stale.Objective = "third"
	if _, err := store.Update(ctx, stale); !errors.Is(err, apperrors.ErrStorageGoalStale) {
		t.Fatalf("Update(stale) error = %v, want ErrStorageGoalStale", err)
	}
}

// TestGoalStoreBeginTurnAdvancesAndStops 验证续行轮次原子递增并受上限约束。
func TestGoalStoreBeginTurnAdvancesAndStops(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewGoalStore(db, time.UTC)
	ctx := context.Background()
	if err := store.Create(ctx, domain.Goal{
		SessionID: "session-1",
		Objective: "work",
		Status:    domain.GoalActive,
		MaxTurns:  2,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	first, err := store.BeginTurn(ctx, "session-1", time.Now())
	if err != nil {
		t.Fatalf("BeginTurn(1) error = %v", err)
	}
	if first.TurnsStarted != 1 || first.Revision != 2 {
		t.Fatalf("BeginTurn(1) = %+v, want rounds 1 revision 2", first)
	}
	if _, err := store.BeginTurn(ctx, "session-1", time.Now()); err != nil {
		t.Fatalf("BeginTurn(2) error = %v", err)
	}
	if _, err := store.BeginTurn(ctx, "session-1", time.Now()); !errors.Is(
		err,
		apperrors.ErrStorageGoalTurnLimit,
	) {
		t.Fatalf("BeginTurn(3) error = %v, want ErrStorageGoalTurnLimit", err)
	}
}

// TestGoalStoreBeginTurnRequiresActive 验证非 active 的 goal 不会被续行。
func TestGoalStoreBeginTurnRequiresActive(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewGoalStore(db, time.UTC)
	ctx := context.Background()
	if err := store.Create(ctx, domain.Goal{
		SessionID: "session-1",
		Objective: "work",
		Status:    domain.GoalPaused,
		MaxTurns:  10,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := store.BeginTurn(ctx, "session-1", time.Now()); !errors.Is(
		err,
		apperrors.ErrStorageGoalStale,
	) {
		t.Fatalf("BeginTurn(paused) error = %v, want ErrStorageGoalStale", err)
	}
}

// TestGoalStoreDelete 验证删除后读取为空。
func TestGoalStoreDelete(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewGoalStore(db, time.UTC)
	ctx := context.Background()
	if err := store.Create(ctx, domain.Goal{
		SessionID: "session-1",
		Objective: "work",
		Status:    domain.GoalActive,
		MaxTurns:  10,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.Delete(ctx, "session-1"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	goal, err := store.Get(ctx, "session-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if goal != nil {
		t.Fatalf("Get() = %+v, want nil after delete", goal)
	}
	if err := store.Delete(ctx, "session-1"); err != nil {
		t.Fatalf("Delete(missing) error = %v", err)
	}
}
