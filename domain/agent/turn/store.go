package turn

import (
	"context"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// TurnStore 是轮次记录的持久化端口。
//
// 接口由领域定义，基础设施实现，装配时注入领域方法。轮次接受事务不走这里：
// 那是跨聚合的原子写，端口留在应用层。
type TurnStore interface {
	// FinishTurn 写入轮次终态；只对仍在运行的轮次生效。
	FinishTurn(ctx context.Context, turnID string, finish TurnFinish) error
	// GetTurn 按标识读取轮次记录；没有记录时 found 为假。
	GetTurn(ctx context.Context, turnID string) (TurnRecord, bool, error)
	// ListTurns 按序号返回会话的轮次记录。
	ListTurns(ctx context.Context, sessionID string) ([]TurnRecord, error)
}

// TodoStore 是轮次清单的持久化端口。
//
// 清单整表替换，没有版本号：最后一次写入赢，轮次开始时清空。
type TodoStore interface {
	// Get 读取会话清单；没有记录时返回空清单且不报错。
	Get(ctx context.Context, sessionID string) (*TurnPlan, error)
	// Save 用给定条目整表替换会话清单。
	Save(ctx context.Context, plan TurnPlan) error
	// Clear 清空会话清单；没有记录时保持原状。
	Clear(ctx context.Context, sessionID string) error
}

// PendingInputStore 是投给下一轮、尚未被接受的输入的持久化端口。
type PendingInputStore interface {
	// Append 按投递顺序保存一批输入，返回补齐标识与时间的副本。
	Append(ctx context.Context, sessionID string, messages []convmessage.Message) ([]convmessage.Message, error)
	// List 按投递顺序返回会话的待处理输入。
	List(ctx context.Context, sessionID string) ([]convmessage.Message, error)
}
