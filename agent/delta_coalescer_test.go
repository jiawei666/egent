package agent

import (
	"errors"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
)

// fakeClock 是测试使用的可控时钟。
type fakeClock struct {
	// current 是当前时间。
	current time.Time
}

// Now 返回当前时间。
func (c *fakeClock) Now() time.Time {
	return c.current
}

// Advance 把当前时间向前推进指定时长。
func (c *fakeClock) Advance(duration time.Duration) {
	c.current = c.current.Add(duration)
}

// TestDeltaCoalescerEmitsFirstImmediatelyAndFlushesPending 验证首条增量立即
// 发送，后续增量在强制发送时合并。
func TestDeltaCoalescerEmitsFirstImmediatelyAndFlushesPending(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{current: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	var emitted []domain.LLMDelta
	coalescer := newDeltaCoalescer(func(delta domain.LLMDelta) error {
		emitted = append(emitted, delta)
		return nil
	})
	coalescer.now = clock.Now
	coalescer.interval = time.Second

	for _, text := range []string{"a", "b", "c"} {
		if err := coalescer.add(domain.LLMDelta{Text: text}); err != nil {
			t.Fatalf("add() error = %v", err)
		}
		clock.Advance(5 * time.Millisecond)
	}
	if len(emitted) != 1 || emitted[0].Text != "a" {
		t.Fatalf("emitted before flush = %#v, want first delta only", emitted)
	}
	if err := coalescer.flush(); err != nil {
		t.Fatalf("flush() error = %v", err)
	}
	if len(emitted) != 2 || emitted[1].Text != "bc" {
		t.Fatalf("emitted after flush = %#v, want merged remainder", emitted)
	}
}

// TestDeltaCoalescerFlushesAtInterval 验证达到时间阈值时发送暂存增量。
func TestDeltaCoalescerFlushesAtInterval(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{current: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	var emitted []domain.LLMDelta
	coalescer := newDeltaCoalescer(func(delta domain.LLMDelta) error {
		emitted = append(emitted, delta)
		return nil
	})
	coalescer.now = clock.Now
	coalescer.interval = 40 * time.Millisecond

	if err := coalescer.add(domain.LLMDelta{Text: "a"}); err != nil {
		t.Fatalf("first add() error = %v", err)
	}
	clock.Advance(10 * time.Millisecond)
	if err := coalescer.add(domain.LLMDelta{Text: "b"}); err != nil {
		t.Fatalf("second add() error = %v", err)
	}
	clock.Advance(35 * time.Millisecond)
	if err := coalescer.add(domain.LLMDelta{Text: "c"}); err != nil {
		t.Fatalf("third add() error = %v", err)
	}

	if len(emitted) != 2 || emitted[1].Text != "bc" {
		t.Fatalf("emitted = %#v, want interval flush of merged text", emitted)
	}
}

// TestDeltaCoalescerFlushesAtByteLimit 验证达到字节阈值时发送暂存增量。
func TestDeltaCoalescerFlushesAtByteLimit(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{current: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	var emitted []domain.LLMDelta
	coalescer := newDeltaCoalescer(func(delta domain.LLMDelta) error {
		emitted = append(emitted, delta)
		return nil
	})
	coalescer.now = clock.Now
	coalescer.interval = time.Second
	coalescer.maxBytes = 10

	if err := coalescer.add(domain.LLMDelta{Text: "a"}); err != nil {
		t.Fatalf("first add() error = %v", err)
	}
	if err := coalescer.add(domain.LLMDelta{Text: "12345"}); err != nil {
		t.Fatalf("second add() error = %v", err)
	}
	if err := coalescer.add(domain.LLMDelta{Text: "67890"}); err != nil {
		t.Fatalf("third add() error = %v", err)
	}

	if len(emitted) != 2 || emitted[1].Text != "1234567890" {
		t.Fatalf("emitted = %#v, want byte-limit flush", emitted)
	}
}

// TestDeltaCoalescerEmitsMergedDeltaOverByteLimit 验证合并后超过字节阈值时
// 整批发送，不拆分暂存增量和新增量。
func TestDeltaCoalescerEmitsMergedDeltaOverByteLimit(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{current: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	var emitted []domain.LLMDelta
	coalescer := newDeltaCoalescer(func(delta domain.LLMDelta) error {
		emitted = append(emitted, delta)
		return nil
	})
	coalescer.now = clock.Now
	coalescer.interval = time.Second
	coalescer.maxBytes = 10

	for _, text := range []string{"a", "12345", "678901"} {
		if err := coalescer.add(domain.LLMDelta{Text: text}); err != nil {
			t.Fatalf("add() error = %v", err)
		}
	}

	if len(emitted) != 2 || emitted[1].Text != "12345678901" {
		t.Fatalf("emitted = %#v, want one merged delta over byte limit", emitted)
	}
}

// TestDeltaCoalescerMergesContentFieldsIndependently 验证正文、推理和摘要
// 分别累加，不要求按内容类型分段。
func TestDeltaCoalescerMergesContentFieldsIndependently(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{current: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	var emitted []domain.LLMDelta
	coalescer := newDeltaCoalescer(func(delta domain.LLMDelta) error {
		emitted = append(emitted, delta)
		return nil
	})
	coalescer.now = clock.Now
	coalescer.interval = time.Second

	for _, delta := range []domain.LLMDelta{
		{Text: "a"},
		{Reasoning: "r"},
		{Text: "b"},
		{ReasoningSummary: "s"},
	} {
		if err := coalescer.add(delta); err != nil {
			t.Fatalf("add() error = %v", err)
		}
	}
	if err := coalescer.flush(); err != nil {
		t.Fatalf("flush() error = %v", err)
	}

	if len(emitted) != 2 {
		t.Fatalf("emitted count = %d, want 2", len(emitted))
	}
	if emitted[0].Text != "a" ||
		emitted[1].Text != "b" ||
		emitted[1].Reasoning != "r" ||
		emitted[1].ReasoningSummary != "s" {
		t.Fatalf("emitted = %#v, want independently merged fields", emitted)
	}
}

// TestDeltaCoalescerPropagatesEmitError 验证发送失败会向上传播。
func TestDeltaCoalescerPropagatesEmitError(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{current: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	wantErr := errors.New("emit failed")
	coalescer := newDeltaCoalescer(func(domain.LLMDelta) error {
		return wantErr
	})
	coalescer.now = clock.Now

	err := coalescer.add(domain.LLMDelta{Text: "a"})
	if !errors.Is(err, wantErr) {
		t.Fatalf("add() error = %v, want %v", err, wantErr)
	}
}

// TestMergeLLMDeltasCombinesContentFields 验证各内容字段分别累加。
func TestMergeLLMDeltasCombinesContentFields(t *testing.T) {
	t.Parallel()

	merged := mergeLLMDeltas(
		domain.LLMDelta{Text: "a", Reasoning: "r1"},
		domain.LLMDelta{Text: "b", ReasoningSummary: "s"},
	)
	if merged.Text != "ab" ||
		merged.Reasoning != "r1" ||
		merged.ReasoningSummary != "s" {
		t.Fatalf("mergeLLMDeltas() = %#v, want combined fields", merged)
	}
}
