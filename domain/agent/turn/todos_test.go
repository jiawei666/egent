package turn

import (
	"context"
	"testing"
	"time"
)

// todoFake 保存最近一次整表替换的清单。
type todoFake struct {
	plan    *TurnPlan
	saves   int
	cleared int
}

func (f *todoFake) Get(context.Context, string) (*TurnPlan, error) {
	if f.plan == nil {
		return nil, nil
	}
	copied := *f.plan
	return &copied, nil
}

func (f *todoFake) Save(_ context.Context, plan TurnPlan) error {
	copied := plan
	f.plan = &copied
	f.saves++
	return nil
}

func (f *todoFake) Clear(context.Context, string) error {
	f.plan = nil
	f.cleared++
	return nil
}

func Test清单替换先按领域规则规范化再落库(t *testing.T) {
	store := &todoFake{}
	todos := NewTodos(store)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	if err := todos.Replace(context.Background(), "session", []TodoItem{
		{Text: " 检查 ", Status: TodoInProgress},
		{Text: "运行", Status: TodoPending},
	}, at); err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 || store.plan.SessionID != "session" || !store.plan.UpdatedAt.Equal(at) {
		t.Fatalf("落库清单 %+v，写入 %d 次", store.plan, store.saves)
	}
	if store.plan.Items[0].Text != "检查" {
		t.Fatalf("条目未规范化：%+v", store.plan.Items)
	}

	// 规则拒绝时不写回：两项进行中不构成唯一答案。
	if err := todos.Replace(context.Background(), "session", []TodoItem{
		{Text: "检查", Status: TodoInProgress},
		{Text: "运行", Status: TodoInProgress},
	}, at); err == nil {
		t.Fatal("两项进行中的清单不应被接受")
	}
	if store.saves != 1 {
		t.Fatalf("规则拒绝后仍然写回，次数 %d", store.saves)
	}

	items, err := todos.Load(context.Background(), "session")
	if err != nil || len(items) != 2 {
		t.Fatalf("读取清单得到 %+v, %v", items, err)
	}
	if err := todos.Clear(context.Background(), "session"); err != nil {
		t.Fatal(err)
	}
	if store.cleared != 1 || store.plan != nil {
		t.Fatalf("清空清单后 %+v，清空 %d 次", store.plan, store.cleared)
	}
}
