package turn

import (
	"context"
	"testing"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// pendingFake 按会话保存投递的待处理输入。
type pendingFake struct {
	appended [][]convmessage.Message
}

func (f *pendingFake) Append(
	_ context.Context,
	_ string,
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	f.appended = append(f.appended, messages)
	return messages, nil
}

func (f *pendingFake) List(context.Context, string) ([]convmessage.Message, error) {
	var all []convmessage.Message
	for _, batch := range f.appended {
		all = append(all, batch...)
	}
	return all, nil
}

func Test待处理输入由领域方法落库(t *testing.T) {
	store := &pendingFake{}
	pending := NewPendingInputs(store)
	if !pending.Persistent() {
		t.Fatal("接入仓储后应报告可用")
	}
	messages := []convmessage.Message{{ID: "input", Role: convmessage.RoleUser}}
	if _, err := pending.Append(context.Background(), "session", messages); err != nil {
		t.Fatal(err)
	}
	if len(store.appended) != 1 || len(store.appended[0]) != 1 {
		t.Fatalf("落库待处理输入 %+v", store.appended)
	}
	list, err := pending.List(context.Background(), "session")
	if err != nil || len(list) != 1 {
		t.Fatalf("读取待处理输入得到 %+v, %v", list, err)
	}

	// 没有仓储时读写分别是报错与空。
	empty := NewPendingInputs(nil)
	if empty.Persistent() {
		t.Fatal("没有仓储时不应报告可用")
	}
	if _, err := empty.Append(context.Background(), "session", messages); err == nil {
		t.Fatal("没有仓储时写入应当报错")
	}
	if list, err := empty.List(context.Background(), "session"); err != nil || list != nil {
		t.Fatalf("没有仓储时读取得到 %+v, %v", list, err)
	}
}
