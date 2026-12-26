package turn

import (
	"errors"
	"testing"
	"time"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

func Test轮次收尾优先处理未消费的输入(t *testing.T) {
	turn := NewTurn(TurnInfo{TurnID: "turn"}, time.Now())
	message := func(id string) convmessage.Message { return convmessage.Message{ID: id} }
	if err := turn.Enqueue("invalid", message("错误")); err == nil {
		t.Fatal("接受了未知投递目标")
	}
	if err := turn.Enqueue("", message("已消费")); err != nil {
		t.Fatal(err)
	}
	if got := turn.Inbox().DrainNextStep(); len(got) != 1 || got[0].ID != "已消费" {
		t.Fatal(got)
	}
	if err := turn.Enqueue(InboxNextTurn, message("下一轮")); err != nil {
		t.Fatal(err)
	}
	if err := turn.Enqueue(InboxNextStep, message("插话")); err != nil {
		t.Fatal(err)
	}
	turn.Finish(&TurnResult{}, nil, time.Now())
	if err := turn.Enqueue(InboxNextStep, message("迟到")); !errors.Is(err, apperrors.ErrRuntimeTurnNotRunning) {
		t.Fatal(err)
	}
	action, got := turn.PlanFinish([]convmessage.Message{message("已持久化")}, true)
	if action != FinishFollowUp || len(got) != 3 || got[0].ID != "插话" || got[1].ID != "下一轮" || got[2].ID != "已持久化" || turn.Inbox().HasPending() {
		t.Fatal(action, got)
	}
}

func Test只有成功且没有遗留输入的轮次才续行目标(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		turn := NewTurn(TurnInfo{}, time.Now())
		want := FinishGoal
		if cancel {
			turn.Cancel()
			want = FinishIdle
			if err := turn.CheckInput(InboxNextTurn); !errors.Is(err, apperrors.ErrRuntimeTurnNotRunning) {
				t.Fatal(err)
			}
		}
		turn.Finish(&TurnResult{}, nil, time.Now())
		if action, _ := turn.PlanFinish(nil, true); action != want {
			t.Fatal(action)
		}
	}
}
