package turn

import (
	"context"
	"fmt"
	"strings"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// PendingInputs 是投给下一轮、尚未被接受的输入的领域方法。
//
// 待处理输入在投递时就落库：轮次进程崩溃或后续启动失败都不会丢，接受事务
// 成功后才连同消费一起删掉。
type PendingInputs struct {
	// store 是待处理输入的持久化端口。
	store PendingInputStore
}

// NewPendingInputs 用待处理输入仓储端口构造领域方法。
func NewPendingInputs(store PendingInputStore) *PendingInputs {
	return &PendingInputs{store: store}
}

// Persistent 报告是否接入了仓储；未接入时没有待处理输入可读可写。
func (p *PendingInputs) Persistent() bool {
	return p != nil && p.store != nil
}

// Append 按投递顺序保存一批待处理输入，返回补齐标识与时间的副本。
func (p *PendingInputs) Append(
	ctx context.Context,
	sessionID string,
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	if !p.Persistent() {
		return nil, fmt.Errorf("runtime: pending input storage is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}
	return p.store.Append(ctx, sessionID, messages)
}

// List 按投递顺序返回会话的待处理输入；未接入仓储时为空。
func (p *PendingInputs) List(ctx context.Context, sessionID string) ([]convmessage.Message, error) {
	if !p.Persistent() {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return p.store.List(ctx, sessionID)
}
