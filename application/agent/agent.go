// Package agent 实现可复用的 Agent 定义和 ReAct 执行循环。
package agent

import (
	"context"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// Agent 是可重复执行隔离轮次的 Agent 定义。
type Agent interface {
	// Description 返回面向调用方的 Agent 描述。
	Description() string
	// Turn 启动一个轮次并返回按顺序产生事件的事件流。
	Turn(ctx context.Context, input agentturn.TurnInput) (TurnStream, error)
	// Compact 主动压缩指定会话中较早的历史并返回本次生成的检查点；
	// 历史只有一轮时返回 nil。
	Compact(
		ctx context.Context,
		sessionID string,
		messages []convmessage.Message,
	) (*modelcontext.ContextCompaction, error)
}

// TurnStream 是轮次的单消费者事件流。
type TurnStream interface {
	// Recv 返回下一条事件；轮次结束后返回 io.EOF。
	Recv(context.Context) (agentturn.TurnEvent, error)
	// Collect 持续消费事件流直到终态，返回结果或失败原因。
	Collect(context.Context) (agentturn.TurnResult, error)
	// Close 取消底层轮次。
	Close() error
}
