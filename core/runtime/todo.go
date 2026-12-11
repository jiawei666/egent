package runtime

import (
	"context"
	"log/slog"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// Todos 返回会话当前的清单条目；没有清单时返回空列表。
//
// 清单是"本轮作战计划"：界面读它来展示，模型通过 todo_write 写它。
func (m *Manager) Todos(
	ctx context.Context,
	sessionID string,
) ([]domain.TodoItem, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m.todoRepo == nil {
		return nil, nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, nil
	}
	todos, err := m.todoRepo.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if todos == nil {
		return nil, nil
	}
	return todos.Items, nil
}

// clearSessionTodos 在轮次开始时清空清单。
//
// 清单只对当轮负责：上一轮的计划留在界面上给人看这一轮做了什么，新一轮
// 开始重新写。清空失败不阻断轮次——那只影响展示，不该让任务跑不起来。
func (m *Manager) clearSessionTodos(ctx context.Context, sessionID string) {
	if m.todoRepo == nil {
		return
	}
	if err := m.todoRepo.Clear(ctx, sessionID); err != nil {
		slog.Warn(
			"clear session todos failed",
			"session_id", sessionID,
			"error", err,
		)
	}
}
