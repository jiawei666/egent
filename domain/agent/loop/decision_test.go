package loop

import (
	"testing"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

func Test硬停和纠错优先于工具执行(t *testing.T) {
	b, err := NewStepBudget([]int{2, 4})
	if err != nil {
		t.Fatal(err)
	}
	text := []convmessage.ContentPart{convmessage.TextPart{Text: "完成"}}
	for _, tc := range []struct {
		step   int
		reason agentmodel.LLMStopReason
		calls  int
		parts  []convmessage.ContentPart
		want   StepDecision
	}{
		{1, agentmodel.LLMStopReasonEndTurn, 0, text, Finish},
		{2, agentmodel.LLMStopReasonToolCalls, 1, nil, ExecuteTools},
		{3, agentmodel.LLMStopReasonMaxTokens, 1, text, Recover},
		{3, agentmodel.LLMStopReasonInvalidOutput, 1, nil, Recover},
		{4, agentmodel.LLMStopReasonToolCalls, 1, nil, Exhausted},
		{4, agentmodel.LLMStopReasonMaxTokens, 1, text, FinalAnswer},
	} {
		if got := b.Decide(tc.step, tc.reason, tc.parts, tc.calls); got != tc.want {
			t.Errorf("%+v 得到 %v", tc, got)
		}
	}
	if b.ForTurn(true).HardStop() != 400 || b.HardStop() != 4 || b.Notice(2) == "" {
		t.Fatal("续行与普通预算混用")
	}
	if _, err = NewStepBudget([]int{3, 3}); err == nil {
		t.Fatal("接受了重复阈值")
	}
}
