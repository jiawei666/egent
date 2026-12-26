package modelcontext

import (
	"context"
	"testing"
)

// checkpointFake 按追加顺序保存检查点。
type checkpointFake struct {
	compactions []ContextCompaction
}

func (f *checkpointFake) Append(_ context.Context, compaction ContextCompaction) error {
	f.compactions = append(f.compactions, compaction)
	return nil
}

func (f *checkpointFake) List(context.Context, string) ([]ContextCompaction, error) {
	return f.compactions, nil
}

func Test压缩检查点由领域方法落库(t *testing.T) {
	store := &checkpointFake{}
	checkpoints := NewCheckpoints(store)
	if !checkpoints.Persistent() {
		t.Fatal("接入仓储后应报告可用")
	}
	if err := checkpoints.Append(context.Background(), ContextCompaction{ID: "c1", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	if len(store.compactions) != 1 {
		t.Fatalf("落库检查点 %+v", store.compactions)
	}
	list, err := checkpoints.List(context.Background(), "session")
	if err != nil || len(list) != 1 {
		t.Fatalf("读取检查点得到 %+v, %v", list, err)
	}
	// 没有会话归属的检查点属于非法写入。
	if err := checkpoints.Append(context.Background(), ContextCompaction{ID: "c2"}); err == nil {
		t.Fatal("缺少会话标识的检查点不应写入")
	}
}

func Test未接入仓储时检查点只在内存(t *testing.T) {
	checkpoints := NewCheckpoints(nil)
	if checkpoints.Persistent() {
		t.Fatal("没有仓储时不应报告可用")
	}
	if err := checkpoints.Append(context.Background(), ContextCompaction{SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	if list, err := checkpoints.List(context.Background(), "session"); err != nil || list != nil {
		t.Fatalf("没有仓储时读取得到 %+v, %v", list, err)
	}
}
