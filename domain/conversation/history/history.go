// Package history 维护对话历史：消息追加与模型可见历史投影。
package history

import (
	"fmt"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"slices"
	"time"
)

// Assign 在消息副本上补齐标识、创建时间和会话内序号。
// 每个会话仅在首条消息缺少序号时读取历史，显式正序号成为后续分配的起点。
func Assign(
	messages []convmessage.Message,
	lastSequence func(string) (int64, error),
	newID func() string,
	now func() time.Time,
) ([]convmessage.Message, error) {
	assigned := slices.Clone(messages)
	previous := make(map[string]int64)
	for i := range assigned {
		message := &assigned[i]
		if message.SessionID == "" {
			return nil, fmt.Errorf("append message: session id is required")
		}
		if message.ID == "" {
			message.ID = newID()
		}
		if message.CreatedAt.IsZero() {
			message.CreatedAt = now()
		}
		if message.Sequence <= 0 {
			sequence, ok := previous[message.SessionID]
			if !ok {
				var err error
				sequence, err = lastSequence(message.SessionID)
				if err != nil {
					return nil, fmt.Errorf("next message sequence: %w", err)
				}
			}
			message.Sequence = sequence + 1
		}
		previous[message.SessionID] = message.Sequence
	}
	return assigned, nil
}
