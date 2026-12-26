package session

import (
	"context"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// closeFake 记录会话关闭时写进仓储的时间。
type closeFake struct {
	session Session
	loads   int
	closed  []time.Time
}

func (f *closeFake) Create(context.Context, *Session) error { return nil }

func (f *closeFake) Get(context.Context, string) (*Session, error) {
	f.loads++
	copied := f.session
	return &copied, nil
}

func (f *closeFake) List(context.Context, int) ([]Session, error) { return nil, nil }

func (f *closeFake) ListChildren(context.Context, string) ([]Session, error) {
	return nil, nil
}

func (f *closeFake) Close(_ context.Context, _ string, closedAt time.Time) error {
	f.closed = append(f.closed, closedAt)
	return nil
}

func (f *closeFake) NextTurnSequence(context.Context, string) (uint64, error) { return 0, nil }

func (f *closeFake) SaveContextAnchor(context.Context, string, modelcontext.ContextAnchor) error {
	return nil
}

func Test会话关闭由领域定下首次关闭时间(t *testing.T) {
	first := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store := &closeFake{session: Session{ID: "session"}}
	sessions := NewSessions(store)

	if err := sessions.Close(context.Background(), "session", first); err != nil {
		t.Fatal(err)
	}
	if len(store.closed) != 1 || !store.closed[0].Equal(first) {
		t.Fatalf("首次关闭写入 %v", store.closed)
	}

	// 已经关闭的会话保留原时间，重复关闭不覆盖。
	store.session.ClosedAt = first
	later := first.Add(time.Hour)
	if err := sessions.Close(context.Background(), "session", later); err != nil {
		t.Fatal(err)
	}
	if len(store.closed) != 2 || !store.closed[1].Equal(first) {
		t.Fatalf("重复关闭写入 %v", store.closed)
	}
}

func Test未接入仓储时只有内存模式(t *testing.T) {
	sessions := NewSessions(nil)
	if sessions.Persistent() {
		t.Fatal("没有仓储时不应报告已接入")
	}
	if _, err := sessions.Load(context.Background(), "session"); err == nil {
		t.Fatal("没有仓储时读取会话应当报错")
	}
}
