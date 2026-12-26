// Package loop 维护智能体循环：推理步骤、步骤预算与纠错反馈。
package loop

import (
	"fmt"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// Loop 掌握一轮内的步骤推进。一次推理的多次请求尝试共用同一步骤。
type Loop struct {
	budget   StepBudget
	step     int
	phase    loopPhase
	decision StepDecision
	pending  []string
	usage    modelcontext.LLMUsage
}

type loopPhase uint8

const (
	ready loopPhase = iota
	awaitingResponse
	awaitingTools
	awaitingCompletion
	ended
)

// Step 描述本步请求可以使用的工具和需要注入的预算提醒。
type Step struct {
	Index  int
	Tools  []agenttool.ToolDefinition
	Notice string
}

// Actions 只包含允许执行的调用或应随助手消息保存的纠错反馈。
type Actions struct {
	Calls    []convmessage.ToolCallPart
	Recovery string
}

// NewLoop 为一次轮次选择独立预算，目标续行使用固定阈值。
func NewLoop(budget StepBudget, goal bool) *Loop {
	return &Loop{budget: budget.ForTurn(goal)}
}

// BeginStep 仅在首步或上一完成步骤要求继续时开放。
func (l *Loop) BeginStep(tools []agenttool.ToolDefinition) (Step, error) {
	if l.phase != ready || l.step >= l.budget.HardStop() {
		return Step{}, fmt.Errorf("agent: cannot begin step after step %d", l.step)
	}
	l.step++
	l.phase = awaitingResponse
	if l.budget.IsFinal(l.step) {
		tools = nil
	}
	return Step{Index: l.step, Tools: tools, Notice: l.budget.Notice(l.step)}, nil
}

// AcceptResponse 每步只接受一次成功响应。提前停止和硬停都禁止执行其中的调用。
func (l *Loop) AcceptResponse(reason agentmodel.LLMStopReason, parts []convmessage.ContentPart, maxTokens int) (Actions, error) {
	if l.phase != awaitingResponse {
		return Actions{}, fmt.Errorf("agent: unexpected model response at step %d", l.step)
	}
	var calls []convmessage.ToolCallPart
	for _, part := range parts {
		switch value := part.(type) {
		case convmessage.ToolCallPart:
			calls = append(calls, value)
		case *convmessage.ToolCallPart:
			if value != nil {
				calls = append(calls, *value)
			}
		}
	}
	l.decision = l.budget.Decide(l.step, reason, parts, len(calls))
	l.phase = awaitingCompletion
	switch l.decision {
	case ExecuteTools:
		l.phase = awaitingTools
		for _, call := range calls {
			l.pending = append(l.pending, call.CallID)
		}
		return Actions{Calls: calls}, nil
	case Recover:
		return Actions{Recovery: RecoveryNotice(reason, maxTokens)}, nil
	default:
		return Actions{}, nil
	}
}

// AcceptToolResults 只在本步全部调用都有对应结果后允许继续。失败结果也算反馈。
func (l *Loop) AcceptToolResults(parts []convmessage.ContentPart) error {
	if l.phase != awaitingTools || len(parts) != len(l.pending) {
		return fmt.Errorf("agent: unexpected tool results at step %d", l.step)
	}
	for i, id := range l.pending {
		part, ok := parts[i].(convmessage.ToolResultPart)
		if p, ptr := parts[i].(*convmessage.ToolResultPart); ptr && p != nil {
			part, ok = *p, true
		}
		if !ok || part.CallID != id {
			return fmt.Errorf("agent: expected tool result %q at step %d position %d", id, l.step, i)
		}
	}
	l.pending = nil
	l.phase = awaitingCompletion
	return nil
}

// CompleteStep 在本步动作完成后判断是否结束。普通回答允许插话延续，硬停不可延长。
func (l *Loop) CompleteStep(hasInput bool) (done bool, err error) {
	if l.phase != awaitingCompletion {
		return false, fmt.Errorf("agent: cannot complete step %d", l.step)
	}
	switch l.decision {
	case ExecuteTools, Recover:
		l.phase = ready
	case Finish:
		if hasInput {
			l.phase = ready
		} else {
			l.phase = ended
		}
	case FinalAnswer:
		l.phase = ended
	case Exhausted:
		l.phase = ended
		return false, fmt.Errorf("agent: step budget exhausted (%d steps)", l.step)
	}
	return l.phase == ended, nil
}
