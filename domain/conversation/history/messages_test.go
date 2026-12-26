package history

import (
	"context"
	"testing"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// messageFake 按追加顺序保存消息并补齐序号。
type messageFake struct {
	messages []convmessage.Message
	short    bool
}

func (f *messageFake) Append(_ context.Context, messages []convmessage.Message) ([]convmessage.Message, error) {
	persisted := make([]convmessage.Message, 0, len(messages))
	for _, message := range messages {
		message.Sequence = int64(len(f.messages) + 1)
		f.messages = append(f.messages, message)
		persisted = append(persisted, message)
	}
	if f.short {
		return persisted[:0], nil
	}
	return persisted, nil
}

func (f *messageFake) List(context.Context, string) ([]convmessage.Message, error) {
	return f.messages, nil
}

func Test消息追加与读取走领域方法(t *testing.T) {
	store := &messageFake{}
	messages := NewMessages(store)
	if !messages.Persistent() {
		t.Fatal("接入仓储后应报告可用")
	}
	persisted, err := messages.Append(context.Background(), []convmessage.Message{
		{ID: "a", Role: convmessage.RoleUser},
		{ID: "b", Role: convmessage.RoleAssistant},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 2 || persisted[1].Sequence != 2 {
		t.Fatalf("追加得到 %+v", persisted)
	}
	list, err := messages.List(context.Background(), "session")
	if err != nil || len(list) != 2 {
		t.Fatalf("读取历史得到 %+v, %v", list, err)
	}
}

func Test消息追加拒绝返回残缺的仓储结果(t *testing.T) {
	messages := NewMessages(&messageFake{short: true})
	if _, err := messages.Append(context.Background(), []convmessage.Message{{ID: "a"}}); err == nil {
		t.Fatal("仓储少返回消息时应当报错")
	}
}

func Test未接入仓储时消息只留在内存(t *testing.T) {
	messages := NewMessages(nil)
	if messages.Persistent() {
		t.Fatal("没有仓储时不应报告可用")
	}
	input := []convmessage.Message{{ID: "a"}}
	persisted, err := messages.Append(context.Background(), input)
	if err != nil || len(persisted) != 1 || persisted[0].ID != "a" {
		t.Fatalf("没有仓储时追加得到 %+v, %v", persisted, err)
	}
	if list, err := messages.List(context.Background(), "session"); err != nil || list != nil {
		t.Fatalf("没有仓储时读取得到 %+v, %v", list, err)
	}
}
