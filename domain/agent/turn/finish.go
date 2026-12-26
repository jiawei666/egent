package turn

import (
	"time"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// FinishAction 是成功收尾后紧接着要做的事。
type FinishAction string

const (
	// FinishIdle 表示没有遗留输入、目标也不可续行，轮次到此为止。
	FinishIdle FinishAction = "idle"
	// FinishFollowUp 表示有遗留输入：先开一个普通后续轮。
	FinishFollowUp FinishAction = "follow_up"
	// FinishGoal 表示没有遗留输入，轮到目标自动续行。
	FinishGoal FinishAction = "goal"
)

// PlanFinish 决定成功收尾之后做什么，并给出要投递的遗留输入。
//
// 两类遗留输入按“下一步在前、下一轮在后”合并成一次后续任务：它们都属于本轮的
// 剩余工作，拆成两轮会让模型丢失上下文。只要有人类或协作输入留下，就先处理输入，
// 目标续行永远排在后面——自动工作给输入让路。
func (t *Turn) PlanFinish(
	persisted []convmessage.Message,
	goalResumable bool,
) (FinishAction, []convmessage.Message) {
	if t.Status() != TurnStatusCompleted {
		return FinishIdle, nil
	}
	nextStep := t.inbox.DrainNextStep()
	nextTurn := t.inbox.DrainNextTurn()
	if len(nextStep)+len(nextTurn)+len(persisted) == 0 {
		if goalResumable {
			return FinishGoal, nil
		}
		return FinishIdle, nil
	}
	pending := make([]convmessage.Message, 0, len(nextStep)+len(nextTurn)+len(persisted))
	pending = append(pending, nextStep...)
	pending = append(pending, nextTurn...)
	return FinishFollowUp, append(pending, persisted...)
}

// TurnFinish 描述轮次终态要写入的事实。
//
// 成功轮次带最终消息与用量；失败、取消与中断只带原因。写入只对仍在运行的轮次
// 生效，先到的终态不可被覆盖。
type TurnFinish struct {
	// Status 是终态。
	Status TurnStatus
	// FailureReason 是失败或中断原因；成功时为空。
	FailureReason string
	// FinalMessageID 是成功轮次的最终助手消息标识。
	FinalMessageID string
	// Usage 是本轮累计 token 用量。
	Usage modelcontext.LLMUsage
	// Model 是本轮使用的主模型标识。
	Model string
	// At 是终态时间。
	At time.Time
}
