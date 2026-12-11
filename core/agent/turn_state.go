package agent

import (
	"context"

	"github.com/jiawei666/egent/core/contextmgr"
	"github.com/jiawei666/egent/domain"
)

// turnState 是轮次内会随步骤变化的状态。
type turnState struct {
	// messages 是本轮模型可见的历史消息。
	messages []domain.Message
	// anchor 是最近一次真实请求的用量锚：轮次内只估锚之后新增的消息。
	anchor domain.ContextAnchor
}

// applyPreparation 应用一次上下文准备结果。
//
// 压缩发生时替换可见历史、作废用量锚，并把检查点或失败广播出去；没压缩时
// 什么也不做。
func (a *ReActAgent) applyPreparation(
	state *turnState,
	prepared contextmgr.Preparation,
	step int,
	writer *eventWriter,
) {
	if prepared.CompactionError != nil {
		writer.emit(domain.TurnEvent{
			Type:      domain.EventContextCompactionFailed,
			StepIndex: step,
			Err:       prepared.CompactionError,
		})
	}
	if prepared.Compaction == nil {
		return
	}
	state.anchor = domain.ContextAnchor{}
	state.messages = cloneMessages(prepared.Request.Messages)
	compactionCopy := *prepared.Compaction
	writer.emit(domain.TurnEvent{
		Type:       domain.EventContextCompacted,
		StepIndex:  step,
		Compaction: &compactionCopy,
	})
}

// callStepModel 执行本步的模型请求。
//
// 它把流式增量和重试事件的转发收在一处，步骤主流程只关心响应和错误。
func (a *ReActAgent) callStepModel(
	ctx context.Context,
	prepared contextmgr.Preparation,
	step int,
	modelCall ModelFunc,
	deltas *deltaCoalescer,
	writer *eventWriter,
) (domain.LLMResponse, error) {
	onRetry := func(retry domain.ModelRetry) {
		retryCopy := retry
		writer.emit(domain.TurnEvent{
			Type:      domain.EventModelRetry,
			StepIndex: step,
			Retry:     &retryCopy,
		})
	}
	return callModelWithRetry(ctx, modelCall, prepared.Request, deltas.add, onRetry)
}
