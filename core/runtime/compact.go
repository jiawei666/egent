package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// CompactSession 主动压缩会话的模型可见历史。
//
// 压缩只在会话没有运行中轮次时执行：并入运行中的轮次会和 Agent 自身的
// 自动压缩竞争同一段历史。返回 nil 表示历史未超出压缩目标范围。
func (m *Manager) CompactSession(
	ctx context.Context,
	sessionID string,
) (*domain.ContextCompaction, error) {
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
	if err := m.requireSession(ctx, sessionID); err != nil {
		return nil, err
	}
	if running := m.latestRunningTurn(sessionID); running != nil {
		return nil, fmt.Errorf(
			"%w: session %s",
			apperrors.ErrRuntimeSessionBusy,
			sessionID,
		)
	}
	agentType, err := m.sessionAgentType(sessionID)
	if err != nil {
		return nil, err
	}
	// 压缩只读取上下文配置并调用摘要模型，不执行工具，因此直接使用注册的
	// Agent 实例，不按会话工具快照重建工具注册表和 Agent。
	registration, err := m.agentRegistration(agentType)
	if err != nil {
		return nil, err
	}

	// 主动压缩发生在轮次之外，内存缓存可能为空（新进程）也可能过期，
	// 因此从仓储重新加载模型可见历史，而不是依赖缓存。
	messages, err := m.sessionMessages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, nil
	}

	compaction, err := registration.Agent.Compact(ctx, sessionID, messages)
	if err != nil {
		return nil, err
	}
	if compaction == nil {
		return nil, nil
	}
	// 检查点已经落库，重新加载让内存缓存和模型可见历史保持一致。
	if _, err := m.reloadSession(ctx, sessionID); err != nil {
		return nil, err
	}
	return compaction, nil
}
