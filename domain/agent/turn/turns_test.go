package turn

import (
	"context"
	"errors"
	"testing"
	"time"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// turnRecordFake 记录终态写入，按标识返回固定记录。
type turnRecordFake struct {
	finishes []TurnFinish
	records  []TurnRecord
}

func (f *turnRecordFake) FinishTurn(_ context.Context, _ string, finish TurnFinish) error {
	f.finishes = append(f.finishes, finish)
	return nil
}

func (f *turnRecordFake) GetTurn(_ context.Context, turnID string) (TurnRecord, bool, error) {
	for _, record := range f.records {
		if record.ID == turnID {
			return record, true, nil
		}
	}
	return TurnRecord{}, false, nil
}

func (f *turnRecordFake) ListTurns(context.Context, string) ([]TurnRecord, error) {
	return f.records, nil
}

func Test轮次终态由结算结果构造并写回(t *testing.T) {
	store := &turnRecordFake{}
	turns := NewTurns(store)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	outcome := TurnOutcome{
		Info:       TurnInfo{TurnID: "turn"},
		Status:     TurnStatusCompleted,
		StartedAt:  at.Add(-time.Minute),
		FinishedAt: at,
		Result: &TurnResult{
			Message: convmessage.Message{ID: "assistant"},
			Usage:   modelcontext.LLMUsage{},
			Model:   "model",
		},
	}
	if err := turns.Settle(context.Background(), "turn", FinishOutcome(outcome)); err != nil {
		t.Fatal(err)
	}
	if len(store.finishes) != 1 {
		t.Fatalf("写入终态 %d 次", len(store.finishes))
	}
	finish := store.finishes[0]
	if finish.Status != TurnStatusCompleted || finish.FinalMessageID != "assistant" ||
		finish.Model != "model" || !finish.At.Equal(at) || finish.FailureReason != "" {
		t.Fatalf("终态事实 %+v", finish)
	}

	failed := TurnOutcome{
		Info:       TurnInfo{TurnID: "turn"},
		Status:     TurnStatusFailed,
		Err:        errors.New("模型失败"),
		FinishedAt: at,
	}
	if got := FinishOutcome(failed); got.FailureReason != "模型失败" || got.FinalMessageID != "" {
		t.Fatalf("失败终态 %+v", got)
	}
}

func Test轮次记录读取走领域方法(t *testing.T) {
	store := &turnRecordFake{records: []TurnRecord{{ID: "turn", SessionID: "session"}}}
	turns := NewTurns(store)
	record, found, err := turns.Load(context.Background(), "turn")
	if err != nil || !found || record.SessionID != "session" {
		t.Fatalf("读取轮次记录得到 %+v, %v, %v", record, found, err)
	}
	if _, found, err := turns.Load(context.Background(), "other"); err != nil || found {
		t.Fatalf("不存在的轮次得到 %v, %v", found, err)
	}
	if records, err := turns.List(context.Background(), "session"); err != nil || len(records) != 1 {
		t.Fatalf("列出轮次得到 %v, %v", records, err)
	}
}

func Test未接入仓储时轮次记录方法报错(t *testing.T) {
	turns := NewTurns(nil)
	if err := turns.Settle(context.Background(), "turn", TurnFinish{}); err == nil {
		t.Fatal("没有仓储时写终态应当报错")
	}
	if _, _, err := turns.Load(context.Background(), "turn"); err == nil {
		t.Fatal("没有仓储时读轮次应当报错")
	}
}
