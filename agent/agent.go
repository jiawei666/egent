// Package agent 实现可复用的 Agent 定义和 ReAct 执行循环。
package agent

import (
	"context"

	"github.com/jiawei666/egent/domain"
)

// Agent 是可重复执行隔离轮次的 Agent 定义。
type Agent interface {
	// Name 返回 Agent 的稳定名称。
	Name() string
	// Description 返回面向调用方的 Agent 描述。
	Description() string
	// Turn 启动一个轮次并返回按顺序产生事件的事件流。
	Turn(ctx context.Context, input domain.TurnInput) (*EventStream, error)
}
