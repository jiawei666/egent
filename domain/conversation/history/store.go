package history

import (
	"context"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// MessageStore 是消息日志的持久化端口。
//
// 历史只追加：消息一旦写入不被改写，压缩检查点也不会删除或覆盖已有消息。
type MessageStore interface {
	// Append 追加一批消息，按原顺序返回补齐标识与序号的记录。
	Append(ctx context.Context, messages []convmessage.Message) ([]convmessage.Message, error)
	// List 按会话内序号返回原始消息。
	List(ctx context.Context, sessionID string) ([]convmessage.Message, error)
}
