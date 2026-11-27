package runtime

import (
	"context"
	"time"
)

// Checkpoint 保存恢复一次轮次所需的不透明状态。
type Checkpoint struct {
	// Info 是检查点所属轮次的身份信息。
	Info TurnInfo
	// Status 是保存检查点时轮次所处的状态。
	Status TurnStatus
	// State 是 Agent 实现自定义的恢复状态。
	State []byte
	// CreatedAt 是检查点创建时间。
	CreatedAt time.Time
	// UpdatedAt 是检查点最后更新时间。
	UpdatedAt time.Time
}

// CheckpointStore 持久化和恢复轮次检查点。
type CheckpointStore interface {
	// Save 保存或覆盖一个轮次检查点。
	Save(ctx context.Context, checkpoint Checkpoint) error
	// Load 按轮次标识读取检查点。
	Load(ctx context.Context, turnID string) (*Checkpoint, error)
	// Delete 删除指定轮次的检查点。
	Delete(ctx context.Context, turnID string) error
}
