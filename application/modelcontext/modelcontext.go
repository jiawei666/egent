package modelcontext

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/application/runtime"
	"github.com/jiawei666/egent/application/sessions"
	convhistory "github.com/jiawei666/egent/domain/conversation/history"
	convcontext "github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// ModelContext 使用同一份会话历史估算和压缩上下文。
type ModelContext struct {
	// state 读取本进程内的轮次状态，避免对运行中的会话压缩。
	state *runtime.State
	// session 读取历史并在压缩后刷新缓存。
	session *sessions.Sessions
}

// New 构造上下文用例，共享内核状态并读取会话历史。
func New(state *runtime.State, session *sessions.Sessions) *ModelContext {
	return &ModelContext{state: state, session: session}
}

// CompactSession 主动压缩会话的模型可见历史。
//
// 压缩只在会话没有运行中轮次时执行：并入运行中的轮次会和 Agent 自身的
// 自动压缩竞争同一段历史。返回 nil 表示历史未超出压缩目标范围。
func (m *ModelContext) CompactSession(
	ctx context.Context,
	sessionID string,
) (*convcontext.ContextCompaction, error) {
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
	if err := m.session.RequireSession(ctx, sessionID); err != nil {
		return nil, err
	}
	if running := m.state.LatestRunningTurn(sessionID); running != nil {
		return nil, fmt.Errorf(
			"%w: session %s",
			apperrors.ErrRuntimeSessionBusy,
			sessionID,
		)
	}
	agentType, err := m.session.SessionAgentType(sessionID)
	if err != nil {
		return nil, err
	}
	// 压缩只读取上下文配置并调用摘要模型，不执行工具，因此直接使用注册的
	// Agent 实例，不按会话工具快照重建工具注册表和 Agent。
	registration, err := m.session.AgentRegistration(agentType)
	if err != nil {
		return nil, err
	}

	// 主动压缩发生在轮次之外，内存缓存可能为空（新进程）也可能过期，
	// 因此从仓储重新加载模型可见历史，而不是依赖缓存。
	messages, err := m.session.SessionMessages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, nil
	}

	compaction, err := registration.Agent.Compact(ctx, sessionID, messages)
	if errors.Is(err, apperrors.ErrContextCompactNoGain) {
		// 主动压缩没有收益不是失败：协议层约定成功返回空响应。
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if compaction == nil {
		return nil, nil
	}
	// 检查点已经落库，重新加载让内存缓存和模型可见历史保持一致。
	if _, err := m.session.Reload(ctx, sessionID); err != nil {
		return nil, err
	}
	return compaction, nil
}

// ContextEstimate 返回会话可见历史的静态 token 估算与最近检查点。
//
// 估算按可见历史计算：被压缩遮蔽的消息不进入模型请求，也就不计入预算。
func (m *ModelContext) ContextEstimate(
	ctx context.Context,
	sessionID string,
) (int, *convcontext.ContextCompaction, error) {
	snapshot, err := m.session.LoadSession(ctx, sessionID)
	if err != nil {
		return 0, nil, err
	}
	compactions, err := m.session.ListCheckpoints(ctx, sessionID)
	if err != nil {
		return 0, nil, fmt.Errorf("runtime: list compactions %s: %w", sessionID, err)
	}
	visible := convhistory.VisibleMessages(snapshot.Messages, compactions)
	var latest *convcontext.ContextCompaction
	if len(compactions) > 0 {
		newest := compactions[len(compactions)-1]
		latest = &newest
	}
	return convcontext.EstimateTokens(visible), latest, nil
}
