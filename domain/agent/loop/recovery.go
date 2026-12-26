package loop

import (
	"fmt"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
)

// RecoveryNotice 返回模型提前停止后注入下一次请求的运行时反馈。
func RecoveryNotice(
	reason agentmodel.LLMStopReason,
	maxTokens int,
) string {
	switch reason {
	case agentmodel.LLMStopReasonMaxTokens:
		return fmt.Sprintf(
			"Runtime notice: the previous model response reached the %d-token "+
				"output limit and was truncated. This step did not execute any "+
				"tools or modify any files. Continue by breaking the task into "+
				"smaller steps, and do not repeat content already preserved.",
			maxTokens,
		)
	case agentmodel.LLMStopReasonPause:
		return "Runtime notice: the previous model response paused before " +
			"completion. This step did not execute any tools or modify any " +
			"files. Continue the unfinished work, and do not repeat content " +
			"already preserved."
	case agentmodel.LLMStopReasonInvalidOutput:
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

// NeedsRecovery 报告模型提前停止后是否要开新一步纠错。
//
// 截断、工具参数无法归一化、提供商暂停和未知停因都属于“响应已经结束但结果不可
// 直接用”：保留已有安全文本、注入运行时反馈，由模型决定下一步。正常结束、请求
// 工具和命中停止序列不需要纠错；拒绝生成属于模型的明确决定，也不追加反馈。
func NeedsRecovery(reason agentmodel.LLMStopReason) bool {
	switch reason {
	case agentmodel.LLMStopReasonMaxTokens,
		agentmodel.LLMStopReasonInvalidOutput,
		agentmodel.LLMStopReasonPause,
		agentmodel.LLMStopReasonOther:
		return true
	default:
		return false
	}
}
