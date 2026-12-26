package turns

import (
	"context"
	"log/slog"
	"strings"
	"time"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// Todos 返回会话当前的清单条目；没有清单时返回空列表。
//
// 清单是"本轮作战计划"：界面读它来展示，模型通过 todo_write 写它。
func (m *Turns) Todos(
	ctx context.Context,
	sessionID string,
) ([]agentturn.TodoItem, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, nil
	}
	return m.todos.Load(ctx, sessionID)
}

// ReplaceTodos 用给定条目整表替换会话清单。
//
// 清单的写入只发生在应用用例里：工具适配器负责把参数解析成条目，落库与时间戳
// 归这里，其他入口（界面、协议）改清单也必须走同一条路径。
func (m *Turns) ReplaceTodos(
	ctx context.Context,
	sessionID string,
	items []agentturn.TodoItem,
) error {
	return m.todos.Replace(ctx, sessionID, items, time.Now())
}

// clearSessionTodos 在轮次开始时清空清单。
//
// 清单只对当轮负责：上一轮的计划留在界面上给人看这一轮做了什么，新一轮
// 开始重新写。清空失败不阻断轮次——那只影响展示，不该让任务跑不起来。
func (m *Turns) clearSessionTodos(ctx context.Context, sessionID string) {
	if m.todos == nil {
		return
	}
	if err := m.todos.Clear(ctx, sessionID); err != nil {
		slog.Warn(
			"clear session todos failed",
			"session_id", sessionID,
			"error", err,
		)
	}
}
