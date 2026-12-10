package domain

import (
	"context"
	"time"
)

// TodoItem 是会话清单里的一条任务。
//
// 清单只描述"这一轮打算做什么"：每轮开始时清空，不跨轮继承。任务是单层的，
// 分组需求写进文字本身，不再引入第二个层级。
type TodoItem struct {
	// Text 是面向人的任务描述。
	Text string `json:"text"`
	// Status 是任务状态：pending、in_progress 或 done。
	Status StepStatus `json:"status"`
}

// SessionTodos 是一个会话当前的作战计划。
type SessionTodos struct {
	// SessionID 是清单所属的会话。
	SessionID string
	// Items 是清单内容，按展示顺序排列。
	Items []TodoItem
	// UpdatedAt 是最后一次整表替换的时间。
	UpdatedAt time.Time
}

// TodoRepository 持久化每个会话最多一份清单。
//
// 清单是整表替换的可变状态：没有版本号，最后一次写入赢；轮次开始时由
// Runtime 清空。
type TodoRepository interface {
	// Get 读取会话清单；没有记录时返回空清单且不报错。
	Get(ctx context.Context, sessionID string) (*SessionTodos, error)
	// Save 用给定条目整表替换会话清单。
	Save(ctx context.Context, todos SessionTodos) error
	// Clear 清空会话清单；没有记录时保持原状。
	Clear(ctx context.Context, sessionID string) error
}
