package loop

import (
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// StepDecision 表示模型响应之后允许的动作。
type StepDecision uint8

const (
	Finish       StepDecision = iota // 无工具调用，收尾前仍可接收插话。
	ExecuteTools                     // 执行本步提出的工具调用。
	Recover                          // 保留已有内容，下一步纠错。
	FinalAnswer                      // 硬停步只能提交正文。
	Exhausted                        // 硬停步没有可用正文。
)

// Decide 先检查硬停，再检查提前停止，避免执行不完整响应中的工具调用。
func (b StepBudget) Decide(step int, reason agentmodel.LLMStopReason, parts []convmessage.ContentPart, calls int) StepDecision {
	if b.IsFinal(step) {
		if hasTextPart(parts) {
			return FinalAnswer
		}
		return Exhausted
	}
	if NeedsRecovery(reason) {
		return Recover
	}
	if calls > 0 {
		return ExecuteTools
	}
	return Finish
}
