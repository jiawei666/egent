package agent

import (
	"context"
	"fmt"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// prepareContext 生成受预算约束的请求视图，并在需要压缩时落库检查点。
//
// 轮次内自动压缩走这条路径：按窗口预算裁剪历史，超出阈值时才摘要。
// 返回的 CompactionError 表示摘要失败但确定性投影仍可使用，由调用方
// 决定是记录事件还是直接报错。
func (a *ReActAgent) prepareContext(
	ctx context.Context,
	turnContext *TurnContext,
	request agentmodel.LLMRequest,
) (modelcontext.Preparation, error) {
	prepared, err := a.config.ContextManager.PrepareRequestWithCompaction(
		ctx,
		request.HistoryRequest(),
		a.config.ModelLimits,
		a.config.Summarizer,
	)
	if err != nil {
		return modelcontext.Preparation{}, fmt.Errorf("agent: prepare context: %w", err)
	}
	return a.persistCompaction(
		ctx,
		prepared,
		turnContext.SessionID,
		turnContext.TurnID,
		turnContext.TurnSequence,
	)
}

// Compact 主动压缩会话历史并返回本次生成的检查点。
//
// 与轮次内的自动压缩共用同一套预算、摘要和落库逻辑，只是触发条件不同：这里
// 不看窗口阈值，保留多少由上下文管理器按消息的轮次和大小决定。历史只有一轮
// 时返回 nil。主动压缩不属于任何轮次，因此检查点只记录所属会话。
func (a *ReActAgent) Compact(
	ctx context.Context,
	sessionID string,
	messages []convmessage.Message,
) (*modelcontext.ContextCompaction, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, nil
	}

	var tools []agenttool.ToolDefinition
	if a.config.Tools != nil {
		tools = a.config.Tools.Definitions()
	}
	prepared, err := a.config.ContextManager.CompactSession(
		ctx,
		a.contextRequest("", messages, tools).HistoryRequest(),
		a.config.ModelLimits,
		a.config.Summarizer,
	)
	if err != nil {
		return nil, fmt.Errorf("agent: compact context: %w", err)
	}
	prepared, err = a.persistCompaction(ctx, prepared, sessionID, "", 0)
	if err != nil {
		return nil, err
	}
	if prepared.CompactionError != nil {
		return nil, prepared.CompactionError
	}
	return prepared.Compaction, nil
}

// contextRequest 构造上下文管理所需的模型请求。
//
// workingDirectory 是会话自己的工作目录；能按目录重建运行时上下文时，
// 提示词里的工作目录和 AGENTS.md 会跟随会话，而不是固定为启动目录。
func (a *ReActAgent) contextRequest(
	workingDirectory string,
	messages []convmessage.Message,
	tools []agenttool.ToolDefinition,
) agentmodel.LLMRequest {
	return agentmodel.LLMRequest{
		Model:              a.config.ModelName,
		InitialInstruction: a.config.Instruction,
		RuntimeContext:     a.workingRuntimeContext(workingDirectory),
		Messages:           cloneMessages(messages),
		Tools:              tools,
		WebSearch:          a.config.WebSearch,
		MaxTokens:          a.config.MaxTokens,
	}
}

// workingRuntimeContext 返回本次请求使用的运行时上下文。
//
// 会话目录与启动目录不同时优先用按目录重建的结果；构建失败或没有提供
// 构建函数时回退到启动时的上下文，保证请求始终有宿主环境说明。
func (a *ReActAgent) workingRuntimeContext(workingDirectory string) string {
	if workingDirectory == "" || a.config.RuntimeContextFor == nil {
		return a.config.RuntimeContext
	}
	built := a.config.RuntimeContextFor(workingDirectory)
	if built == "" {
		return a.config.RuntimeContext
	}
	return built
}

// persistCompaction 填充检查点的归属字段并写入压缩仓储。
func (a *ReActAgent) persistCompaction(
	ctx context.Context,
	prepared modelcontext.Preparation,
	sessionID string,
	turnID string,
	turnSequence uint64,
) (modelcontext.Preparation, error) {
	if prepared.Compaction == nil {
		return prepared, nil
	}

	prepared.Compaction.SessionID = sessionID
	prepared.Compaction.TurnID = turnID
	prepared.Compaction.TurnSequence = turnSequence
	prepared.Compaction.SummaryMessage.SessionID = sessionID
	prepared.Compaction.SummaryMessage.TurnID = turnID
	prepared.Compaction.SummaryMessage.TurnSequence = turnSequence
	if a.config.Checkpoints.Persistent() {
		if err := a.config.Checkpoints.Append(ctx, *prepared.Compaction); err != nil {
			return modelcontext.Preparation{}, fmt.Errorf(
				"agent: persist context compaction: %w",
				err,
			)
		}
	}
	return prepared, nil
}
