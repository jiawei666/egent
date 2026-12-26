package loop

import (
	"strings"
	"testing"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

func Test循环按纠错工具插话推进到硬停(t *testing.T) {
	budget, err := NewStepBudget([]int{2, 4})
	if err != nil {
		t.Fatal(err)
	}
	loop := NewLoop(budget, false)
	tools := []agenttool.ToolDefinition{{Name: "read"}}
	calls := []convmessage.ContentPart{convmessage.ToolCallPart{CallID: "a"}, &convmessage.ToolCallPart{CallID: "b"}}
	text := convmessage.TextPart{Text: "完成"}
	for i, tc := range []struct {
		reason  agentmodel.LLMStopReason
		parts   []convmessage.ContentPart
		pending bool
	}{
		{agentmodel.LLMStopReasonMaxTokens, calls, false},
		{agentmodel.LLMStopReasonToolCalls, calls, false},
		{agentmodel.LLMStopReasonEndTurn, []convmessage.ContentPart{text}, true},
		{agentmodel.LLMStopReasonMaxTokens, append(calls, text), true},
	} {
		step, err := loop.BeginStep(tools)
		if err != nil || step.Index != i+1 || (step.Notice != "") != (i == 1 || i == 3) || (len(step.Tools) == 0) != (i == 3) {
			t.Fatalf("步骤 %d: %+v %v", i+1, step, err)
		}
		actions, err := loop.AcceptResponse(tc.reason, tc.parts, 512)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if !strings.Contains(actions.Recovery, "512") {
				t.Fatal(actions)
			}
		} else if actions.Recovery != "" {
			t.Fatal(actions)
		}
		if i == 1 {
			if len(actions.Calls) != 2 || actions.Calls[0].CallID != "a" || actions.Calls[1].CallID != "b" {
				t.Fatal(actions)
			}
			if _, err := loop.CompleteStep(false); err == nil {
				t.Fatal("跳过工具结果仍然完成了步骤")
			}
			a, b := convmessage.ToolResultPart{CallID: "a"}, convmessage.ToolResultPart{CallID: "b", IsError: true}
			for _, parts := range [][]convmessage.ContentPart{{a}, {b, a}, {a, a}} {
				if err := loop.AcceptToolResults(parts); err == nil {
					t.Fatal("接受了缺失或错配的结果")
				}
			}
			if err := loop.AcceptToolResults([]convmessage.ContentPart{a, &b}); err != nil {
				t.Fatal(err)
			}
		} else if len(actions.Calls) != 0 {
			t.Fatal(actions)
		}
		done, err := loop.CompleteStep(tc.pending)
		if err != nil || done != (i == 3) {
			t.Fatalf("步骤 %d 结束=%v %v", i+1, done, err)
		}
	}
	if _, err := loop.BeginStep(tools); err == nil {
		t.Fatal("硬停后仍能继续")
	}
}

func Test循环拒绝乱序重复和结束后推进(t *testing.T) {
	budget, err := NewStepBudget([]int{2})
	if err != nil {
		t.Fatal(err)
	}
	loop := NewLoop(budget, false)
	respond := func() error {
		_, err := loop.AcceptResponse(agentmodel.LLMStopReasonEndTurn, []convmessage.ContentPart{convmessage.TextPart{Text: "完成"}}, 128)
		return err
	}
	if respond() == nil {
		t.Fatal("未开始便接受响应")
	}
	if _, err := loop.BeginStep(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.BeginStep(nil); err == nil {
		t.Fatal("重复开始")
	}
	if _, err := loop.CompleteStep(false); err == nil {
		t.Fatal("没有响应便完成")
	}
	if err := respond(); err != nil {
		t.Fatal(err)
	}
	if respond() == nil {
		t.Fatal("重复接受响应")
	}
	if done, err := loop.CompleteStep(false); err != nil || !done {
		t.Fatal(done, err)
	}
	if _, err := loop.CompleteStep(true); err == nil {
		t.Fatal("重复完成")
	}
	if _, err := loop.BeginStep(nil); err == nil {
		t.Fatal("结束后仍能继续")
	}
}
