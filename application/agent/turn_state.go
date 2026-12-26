package agent

import (
	"context"

	"github.com/jiawei666/egent/application/model"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// turnState 是轮次内会随步骤变化的状态。
type turnState struct {
	// messages 是本轮模型可见的历史消息。
	messages []convmessage.Message
	// anchor 是最近一次真实请求的用量锚：轮次内只估锚之后新增的消息。
	anchor modelcontext.ContextAnchor
}

// applyPreparation 应用一次上下文准备结果。
//
// 压缩发生时替换可见历史、作废用量锚，并把检查点或失败广播出去；没压缩时
// 什么也不做。
func (a *ReActAgent) applyPreparation(
	state *turnState,
	prepared modelcontext.Preparation,
	step int,
	writer *eventWriter,
) {
	if prepared.CompactionError != nil {
		writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventContextCompactionFailed,
			StepIndex: step,
			Err:       prepared.CompactionError,
		})
	}
	if prepared.Compaction == nil {
		return
	}
	state.anchor = modelcontext.ContextAnchor{}
	state.messages = cloneMessages(prepared.Request.Messages)
	compactionCopy := *prepared.Compaction
	writer.emit(agentturn.TurnEvent{
		Type:       agentturn.EventContextCompacted,
		StepIndex:  step,
		Compaction: &compactionCopy,
	})
}

// callStepModel 执行本步的模型请求。
//
// 它把流式增量和重试事件的转发收在一处，步骤主流程只关心响应和错误。
func (a *ReActAgent) callStepModel(
	ctx context.Context,
	request agentmodel.LLMRequest,
	step int,
	modelCall ModelFunc,
	deltas *deltaCoalescer,
	writer *eventWriter,
) (model.LLMResponse, error) {
	onRetry := func(retry agentturn.ModelRetry) {
		retryCopy := retry
		writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventModelRetry,
			StepIndex: step,
			Retry:     &retryCopy,
		})
	}
	return a.callModelWithRetry(ctx, modelCall, request, deltas.add, onRetry)
}
