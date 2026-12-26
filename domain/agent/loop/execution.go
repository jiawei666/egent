package loop

import (
	"context"
	"fmt"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// Inference 记录一次成功推理的输出与实际使用的输出上限。
type Inference struct {
	Message    convmessage.Message
	StopReason agentmodel.LLMStopReason
	MaxTokens  int
	Usage      modelcontext.LLMUsage
}

// StepExecution 提供单步执行所需的外部能力。写入响应后才能启动有副作用的工具。
type StepExecution interface {
	Infer(context.Context, Step) (Inference, error)
	RecordResponse(context.Context, convmessage.Message, string) (convmessage.Message, error)
	ExecuteTools(context.Context, []convmessage.ToolCallPart) ([]convmessage.ContentPart, error)
	// StepCompleted 发布完成事件，再报告是否已收到下一步输入。
	StepCompleted() bool
}

// StepResult 仅在循环结束时携带完整轮次结果。
type StepResult struct {
	Done   bool
	Result agentturn.TurnResult
}

// Run 推进一轮推理。调用方可在单步外包裹观测和取消逻辑。
func (l *Loop) Run(tools []agenttool.ToolDefinition, execute func(Step) (StepResult, error)) (agentturn.TurnResult, error) {
	for {
		step, err := l.BeginStep(tools)
		if err != nil {
			return agentturn.TurnResult{}, err
		}
		outcome, err := execute(step)
		if err != nil {
			return agentturn.TurnResult{}, err
		}
		if outcome.Done != (l.phase == ended) {
			return agentturn.TurnResult{}, fmt.Errorf("agent: inconsistent outcome at step %d", step.Index)
		}
		if outcome.Done {
			return outcome.Result, nil
		}
	}
}

// ExecuteStep 按推理、记录、行动、观察的顺序执行本步。纠错消息与原响应一起追加。
func (l *Loop) ExecuteStep(ctx context.Context, step Step, execution StepExecution) (StepResult, error) {
	if l.phase != awaitingResponse || step.Index != l.step {
		return StepResult{}, fmt.Errorf("agent: unexpected step %d", step.Index)
	}
	response, err := execution.Infer(ctx, step)
	if err != nil {
		return StepResult{}, err
	}
	l.usage.InputTokens += response.Usage.InputTokens
	l.usage.OutputTokens += response.Usage.OutputTokens
	l.usage.TotalTokens += response.Usage.TotalTokens
	l.usage.CachedInputTokens += response.Usage.CachedInputTokens
	actions, err := l.AcceptResponse(response.StopReason, response.Message.Parts, response.MaxTokens)
	if err != nil {
		return StepResult{}, err
	}
	assistant, err := execution.RecordResponse(ctx, response.Message, actions.Recovery)
	if err != nil {
		return StepResult{}, err
	}
	if len(actions.Calls) > 0 {
		results, err := execution.ExecuteTools(ctx, actions.Calls)
		if err != nil {
			return StepResult{}, err
		}
		if err := l.AcceptToolResults(results); err != nil {
			return StepResult{}, err
		}
	}
	done, err := l.CompleteStep(execution.StepCompleted())
	if err != nil || !done {
		return StepResult{}, err
	}
	return StepResult{Done: true, Result: agentturn.TurnResult{Message: assistant, Usage: l.usage}}, nil
}
