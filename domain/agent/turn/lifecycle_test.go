package turn

import (
	"context"
	"errors"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	"testing"
	"time"
)

func Test轮次只结算一次(t *testing.T) {
	info := TurnInfo{TurnID: "turn", ParentTurnID: "parent", TurnSequence: 2, SessionID: "session", AgentType: agentsession.AgentTypeSub}
	start := time.Unix(100, 0)
	end := start.Add(time.Minute)
	result := &TurnResult{Model: "model"}
	failure := errors.New("执行失败")
	for _, tc := range []struct {
		name    string
		cancel  bool
		result  *TurnResult
		err     error
		status  TurnStatus
		wantErr error
	}{
		{"正常完成", false, result, nil, TurnStatusCompleted, nil},
		{"错误优先于结果", false, result, failure, TurnStatusFailed, failure},
		{"流取消不等于显式取消", false, nil, context.Canceled, TurnStatusFailed, context.Canceled},
		{"取消后到达结果", true, result, nil, TurnStatusCanceled, context.Canceled},
		{"取消后关流报错", true, nil, failure, TurnStatusCanceled, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turn := NewTurn(info, start)
			if turn.Status() != TurnStatusRunning || turn.Status().IsTerminal() {
				t.Fatal("新轮次应处于运行状态")
			}
			if tc.cancel && (!turn.Cancel() || turn.Status() != TurnStatusCanceled || turn.Cancel()) {
				t.Fatal("首次取消应立即生效且仅生效一次")
			}
			if !turn.Finish(tc.result, tc.err, end) || turn.Cancel() || turn.Finish(nil, failure, end.Add(time.Minute)) {
				t.Fatal("轮次只能结算一次")
			}
			want := TurnOutcome{Info: info, StartedAt: start, FinishedAt: end, Status: tc.status, Err: tc.wantErr}
			if tc.status == TurnStatusCompleted {
				want.Result = result
			}
			if got := turn.Outcome(); got != want || !turn.Status().IsTerminal() {
				t.Fatalf("结算得到 %+v，期望 %+v", got, want)
			}
		})
	}
}

func Test轮次缺少完成结果按失败结算(t *testing.T) {
	turn := NewTurn(TurnInfo{}, time.Time{})
	if !turn.Finish(nil, nil, time.Time{}) || turn.Status() != TurnStatusFailed || turn.Outcome().Err == nil {
		t.Fatalf("缺少完成结果时应记录失败原因，得到 %+v", turn.Outcome())
	}
}

func Test轮次回放保留身份时间和终态(t *testing.T) {
	start := time.Unix(100, 0)
	end := start.Add(time.Minute)
	info := TurnInfo{TurnID: "turn", ParentTurnID: "parent", TurnSequence: 2, SessionID: "session", AgentType: agentsession.AgentTypeSub}
	for _, tc := range []struct {
		recorded, want TurnStatus
		finished       *time.Time
		wantTime       time.Time
	}{
		{TurnStatusCompleted, TurnStatusCompleted, &end, end},
		{TurnStatusCanceled, TurnStatusCanceled, &end, end},
		{TurnStatusFailed, TurnStatusFailed, &end, end},
		{TurnStatusInterrupted, TurnStatusFailed, &end, end},
		{TurnStatusRunning, TurnStatusFailed, nil, start},
	} {
		turn := RestoreTurn(TurnRecord{
			ID: info.TurnID, ParentTurnID: info.ParentTurnID, TurnSequence: info.TurnSequence,
			SessionID: info.SessionID, AgentType: info.AgentType, StartedAt: start,
			Status: tc.recorded, FinishedAt: tc.finished, FailureReason: "原始原因",
		})
		if turn.Cancel() || turn.Finish(&TurnResult{}, nil, end) {
			t.Fatal("回放的轮次不能再取消或结算")
		}
		got := turn.Outcome()
		if got.Info != info || got.Status != tc.want || got.StartedAt != start || got.FinishedAt != tc.wantTime || got.Result != nil {
			t.Fatalf("回放 %s 得到 %+v", tc.recorded, got)
		}
		switch tc.want {
		case TurnStatusCanceled:
			if got.Err != context.Canceled {
				t.Fatalf("取消原因不符 %v", got.Err)
			}
		case TurnStatusFailed:
			if got.Err == nil || got.Err.Error() != "原始原因" {
				t.Fatalf("失败原因不符 %v", got.Err)
			}
		default:
			if got.Err != nil {
				t.Fatal(got.Err)
			}
		}
	}
}
