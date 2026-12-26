package history

import (
	"context"
	"fmt"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// Messages 是消息日志对应用层暴露的领域方法。
//
// 追加与读取都在这里：会话初始输入、每一步的助手消息、工具结果与收尾消息
// 都经同一个追加入口写入历史。
type Messages struct {
	// store 是消息日志的持久化端口。
	store MessageStore
}

// NewMessages 用消息日志仓储端口构造领域方法。
func NewMessages(store MessageStore) *Messages {
	return &Messages{store: store}
}

// Persistent 报告是否接入了仓储；未接入时消息只留在内存。
func (m *Messages) Persistent() bool {
	return m != nil && m.store != nil
}

// Append 追加一批消息，返回补齐标识与序号后的记录。
//
// 仓储未接入时原样返回输入，调用方继续使用内存消息。
func (m *Messages) Append(
	ctx context.Context,
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	if !m.Persistent() || len(messages) == 0 {
		return messages, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	persisted, err := m.store.Append(ctx, messages)
	if err != nil {
		return nil, err
	}
	if len(persisted) != len(messages) {
		return nil, fmt.Errorf(
			"history: message store returned %d messages for %d inputs",
			len(persisted),
			len(messages),
		)
	}
	return persisted, nil
}

// List 按会话内序号返回原始消息；未接入仓储时为空。
func (m *Messages) List(ctx context.Context, sessionID string) ([]convmessage.Message, error) {
	if !m.Persistent() {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.store.List(ctx, sessionID)
}
