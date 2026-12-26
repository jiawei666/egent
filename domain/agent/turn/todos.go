package turn

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Todos 是轮次清单对应用层暴露的领域方法。
//
// 清单整表替换：写入前按领域规则规范化条目，再连同会话与时间一起落库。
type Todos struct {
	// store 是清单的持久化端口。
	store TodoStore
}

// NewTodos 用清单仓储端口构造领域方法。
func NewTodos(store TodoStore) *Todos {
	return &Todos{store: store}
}

// Load 返回会话当前的清单条目；没有清单时返回 nil。
func (t *Todos) Load(ctx context.Context, sessionID string) ([]TodoItem, error) {
	if t == nil || t.store == nil {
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
		return nil, nil
	}
	plan, err := t.store.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		return nil, nil
	}
	return plan.Items, nil
}

// Replace 用给定条目整表替换会话清单。
func (t *Todos) Replace(
	ctx context.Context,
	sessionID string,
	items []TodoItem,
	now time.Time,
) error {
	if t == nil || t.store == nil {
		return fmt.Errorf("runtime: todo storage is not configured")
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
	normalized, err := NormalizeTodos(items)
	if err != nil {
		return err
	}
	return t.store.Save(ctx, TurnPlan{
		SessionID: sessionID,
		Items:     normalized,
		UpdatedAt: now,
	})
}

// Clear 清空会话清单；没有记录时保持原状。
func (t *Todos) Clear(ctx context.Context, sessionID string) error {
	if t == nil || t.store == nil {
		return fmt.Errorf("runtime: todo storage is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return t.store.Clear(ctx, sessionID)
}
