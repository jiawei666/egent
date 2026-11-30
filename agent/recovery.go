package agent

import (
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
)

// shouldContinueWithModel 报告停止原因是否应作为运行时反馈交给模型继续决策。
func shouldContinueWithModel(reason domain.LLMStopReason) bool {
	switch reason {
	case domain.LLMStopReasonMaxTokens,
		domain.LLMStopReasonInvalidOutput,
		domain.LLMStopReasonPause,
		domain.LLMStopReasonOther:
		return true
	default:
		return false
	}
}

// modelRecoveryNotice 返回模型提前停止后注入下一次请求的运行时反馈。
func modelRecoveryNotice(
	reason domain.LLMStopReason,
	maxTokens int,
) string {
	switch reason {
	case domain.LLMStopReasonMaxTokens:
		return fmt.Sprintf(
			"Runtime notice: the previous model response reached the %d-token "+
				"output limit and was truncated. This step did not execute any "+
				"tools or modify any files. Continue by breaking the task into "+
				"smaller steps, and do not repeat content already preserved.",
			maxTokens,
		)
	case domain.LLMStopReasonPause:
		return "Runtime notice: the previous model response paused before " +
			"completion. This step did not execute any tools or modify any " +
			"files. Continue the unfinished work, and do not repeat content " +
			"already preserved."
	case domain.LLMStopReasonInvalidOutput:
		return "Runtime notice: the tool arguments in the previous model " +
			"response could not be parsed. This step did not execute any tools " +
			"or modify any files. Regenerate complete, valid JSON arguments."
	default:
		return "Runtime notice: the previous model response ended early for an " +
			"unknown reason. This step did not execute any tools or modify any " +
			"files. Continue from the preserved content; if you cannot continue, " +
			"explain what assistance you need from the user."
	}
}

// newModelRecoveryMessage 构造发给模型的运行时恢复指令。
//
// Anthropic 只接受顶层 system 消息，因此这里使用 user 角色以保留对话顺序；
// Source 标记为 Agent，表示这不是直接的人类输入。
func newModelRecoveryMessage(
	turnContext *TurnContext,
	step int,
	reason domain.LLMStopReason,
	maxTokens int,
) domain.Message {
	return domain.Message{
		ID:           newID("user"),
		SessionID:    turnContext.SessionID,
		TurnID:       turnContext.TurnID,
		TurnSequence: turnContext.TurnSequence,
		StepSeq:      step,
		Role:         domain.RoleUser,
		Source: domain.MessageSource{
			Kind: domain.MessageSourceAgent,
		},
		Parts: []domain.ContentPart{
			domain.TextPart{
				Text: modelRecoveryNotice(reason, maxTokens),
			},
		},
		CreatedAt: time.Now(),
	}
}
