package agent

import (
	"time"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
)

const (
	// deltaCoalesceInterval 是连续增量发送之间的默认最小间隔。
	deltaCoalesceInterval = 40 * time.Millisecond
	// deltaCoalesceBytes 是触发立即发送的累计内容字节数。
	deltaCoalesceBytes = 256
)

// deltaCoalescer 合并连续的模型增量，降低事件广播和界面渲染压力。
//
// 第一条增量立即发送，保证首字延迟不受合并影响；后续增量按正文、推理和
// 摘要字段分别合并，并在达到时间或字节阈值时发送。时间阈值在收到下一条
// 增量时检查，模型调用返回时由调用方强制发送剩余内容。
type deltaCoalescer struct {
	// emit 发送一条合并后的增量。
	emit func(agentmodel.LLMDelta) error
	// now 返回当前时间，测试可以替换为可控时钟。
	now func() time.Time
	// interval 是两次发送之间的最小间隔。
	interval time.Duration
	// maxBytes 是触发立即发送的累计内容字节数，单批可能略超该值。
	maxBytes int
	// pending 是尚未发送的增量。
	pending agentmodel.LLMDelta
	// hasPending 表示 pending 中是否有待发送内容。
	hasPending bool
	// started 表示是否已经发送过第一条增量。
	started bool
	// lastEmit 是最近一次发送增量的时间。
	lastEmit time.Time
}

// newDeltaCoalescer 创建使用默认阈值的增量合并器。
func newDeltaCoalescer(emit func(agentmodel.LLMDelta) error) *deltaCoalescer {
	return &deltaCoalescer{
		emit:     emit,
		now:      time.Now,
		interval: deltaCoalesceInterval,
		maxBytes: deltaCoalesceBytes,
	}
}

// add 接收一条模型增量，并按时间或字节阈值决定是否发送。
func (c *deltaCoalescer) add(delta agentmodel.LLMDelta) error {
	if deltaIsEmpty(delta) {
		return nil
	}

	now := c.now()
	if !c.started {
		c.started = true
		return c.emitNow(delta, now)
	}

	if c.hasPending {
		delta = mergeLLMDeltas(c.pending, delta)
	}

	c.stage(delta)
	return c.flushIfReady(now)
}

// stage 暂存一条待发送增量，不判断发送阈值。
func (c *deltaCoalescer) stage(delta agentmodel.LLMDelta) {
	c.pending = delta
	c.hasPending = true
}

// flush 立即发送尚未发送的增量。
func (c *deltaCoalescer) flush() error {
	return c.flushPendingAt(c.now())
}

// flushIfReady 在累计字节数或发送间隔达到阈值时发送暂存增量。
func (c *deltaCoalescer) flushIfReady(now time.Time) error {
	if deltaBytes(c.pending) >= c.maxBytes ||
		now.Sub(c.lastEmit) >= c.interval {
		return c.flushPendingAt(now)
	}
	return nil
}

// emitNow 立即发送一条增量并记录发送时间。
func (c *deltaCoalescer) emitNow(delta agentmodel.LLMDelta, now time.Time) error {
	if err := c.emit(delta); err != nil {
		return err
	}
	c.lastEmit = now
	return nil
}

// flushPendingAt 在指定时间发送暂存增量。
func (c *deltaCoalescer) flushPendingAt(now time.Time) error {
	if !c.hasPending {
		return nil
	}
	delta := c.pending
	c.pending = agentmodel.LLMDelta{}
	c.hasPending = false
	return c.emitNow(delta, now)
}

// mergeLLMDeltas 按字段合并两条增量的正文、推理和摘要内容。
func mergeLLMDeltas(
	current agentmodel.LLMDelta,
	next agentmodel.LLMDelta,
) agentmodel.LLMDelta {
	current.Text += next.Text
	current.Reasoning += next.Reasoning
	current.ReasoningSummary += next.ReasoningSummary
	return current
}

// deltaBytes 返回增量内容的字节数。
func deltaBytes(delta agentmodel.LLMDelta) int {
	return len(delta.Text) + len(delta.Reasoning) + len(delta.ReasoningSummary)
}

// deltaIsEmpty 报告增量是否不包含任何内容。
func deltaIsEmpty(delta agentmodel.LLMDelta) bool {
	return delta.Text == "" &&
		delta.Reasoning == "" &&
		delta.ReasoningSummary == ""
}
