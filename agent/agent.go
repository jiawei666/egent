// Package agent 实现可复用的 Agent 定义和 ReAct 执行循环。
package agent

import (
	"context"

	"github.com/jiawei666/egent/domain"
)

// Agent 是可重复执行隔离轮次的 Agent 定义。
type Agent interface {
	// Description 返回面向调用方的 Agent 描述。
	Description() string
	// Turn 启动一个轮次并返回按顺序产生事件的事件流。
	Turn(ctx context.Context, input domain.TurnInput) (*EventStream, error)
	// Compact 主动压缩指定会话中较早的历史并返回本次生成的检查点；
	// 历史只有一轮时返回 nil。
	Compact(
		ctx context.Context,
		sessionID string,
		messages []domain.Message,
	) (*domain.ContextCompaction, error)
}
