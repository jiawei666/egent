package modelcontext

import "context"

// CheckpointStore 是压缩检查点的持久化端口。
//
// 检查点单独保存，不删除或覆盖已有消息；同一会话可以保留多个历史检查点，
// 模型可见历史取其中最新的一条。
type CheckpointStore interface {
	// Append 保存一次压缩检查点。
	Append(ctx context.Context, compaction ContextCompaction) error
	// List 按创建顺序返回指定会话的压缩检查点。
	List(ctx context.Context, sessionID string) ([]ContextCompaction, error)
}
