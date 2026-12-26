package modelcontext

import (
	"context"
	"fmt"
)

// Checkpoints 是压缩检查点对应用层暴露的领域方法。
//
// 摘要内容由 Manager 生成，落库在这里：检查点与它替代的消息范围一起保存，
// 原始消息不动。
type Checkpoints struct {
	// store 是检查点的持久化端口。
	store CheckpointStore
}

// NewCheckpoints 用检查点仓储端口构造领域方法。
func NewCheckpoints(store CheckpointStore) *Checkpoints {
	return &Checkpoints{store: store}
}

// Persistent 报告是否接入了仓储；未接入时压缩只留在内存。
func (c *Checkpoints) Persistent() bool {
	return c != nil && c.store != nil
}

// Append 保存一次压缩检查点。
func (c *Checkpoints) Append(ctx context.Context, compaction ContextCompaction) error {
	if !c.Persistent() {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if compaction.SessionID == "" {
		return fmt.Errorf("modelcontext: checkpoint session id is required")
	}
	return c.store.Append(ctx, compaction)
}

// List 按创建顺序返回指定会话的压缩检查点；未接入仓储时为空。
func (c *Checkpoints) List(ctx context.Context, sessionID string) ([]ContextCompaction, error) {
	if !c.Persistent() {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.store.List(ctx, sessionID)
}
