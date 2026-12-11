package agent

import (
	"fmt"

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
