package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// TestThinkingWidthGrowsAndShrinks 验证乱码区宽度随思考逐列展开和收回。
func TestThinkingWidthGrowsAndShrinks(t *testing.T) {
	current := testModel(t)
	current.width = 96
	current.thinkingWidth = scrambleIdleColumnsFor(current.width)

	current.thinking = true
	for range scrambleMaxColumns + 2 {
		current.advanceThinking()
	}
	if current.thinkingWidth != scrambleTargetColumns(current.width) {
		t.Fatalf("width = %d, want fully expanded %d",
			current.thinkingWidth, scrambleTargetColumns(current.width))
	}

	current.thinking = false
	for range scrambleMaxColumns + 2 {
		current.advanceThinking()
	}
	if current.thinkingWidth != scrambleIdleColumnsFor(current.width) {
		t.Fatalf("width = %d, want collapsed %d",
			current.thinkingWidth, scrambleIdleColumnsFor(current.width))
	}
}

// TestThinkingWidthMovesOneColumnPerTick 验证宽度每帧只变一列。
//
// 一次跳到目标宽度会显得突兀，逐列变化才是平滑的过渡。
func TestThinkingWidthMovesOneColumnPerTick(t *testing.T) {
	current := testModel(t)
	current.width = 96
	current.thinkingWidth = scrambleIdleColumnsFor(current.width)
	current.thinking = true

	before := current.thinkingWidth
	current.advanceThinking()
	if got := current.thinkingWidth - before; got != 1 {
		t.Fatalf("width delta = %d, want exactly one column", got)
	}
}

// TestStepStartedRestartsScrambleEntrance 验证每个步骤重新入场。
//
// 入场不再把宽度直接砍到初始值：标记为回落，让心跳逐列收回去。
func TestStepStartedRestartsScrambleEntrance(t *testing.T) {
	current := testModel(t)
	current.runStep = 40
	current.thinkingWidth = scrambleMaxColumns

	current.handleSessionEvent(sessionEvent("turn-1", 0, domain.TurnEvent{Type: domain.EventStepStarted, OccurredAt: time.Now()}))

	if current.stepStartStep != 40 {
		t.Fatalf("step start = %d, want the current tick", current.stepStartStep)
	}
	if !current.thinkingCollapse {
		t.Fatal("new step must collapse the scramble area before growing again")
	}
	if got := current.thinkingWidth; got != scrambleMaxColumns {
		t.Fatalf("width = %d, want the collapse to start from %d", got, scrambleMaxColumns)
	}
	if current.thinkingFrames() != 0 {
		t.Fatalf("frames since step start = %d, want 0", current.thinkingFrames())
	}
}

// TestThinkingWidthCollapsesBeforeGrowing 验证回落期间不会因新的思考立刻变宽。
//
// 上一步堆满列数、下一步骤马上又开始思考时，宽度要先逐列收回初始宽度再
// 逐列展开；否则回落被新思考打断，观感是宽度中途又拱回去。
func TestThinkingWidthCollapsesBeforeGrowing(t *testing.T) {
	current := testModel(t)
	current.width = 96
	current.thinkingWidth = scrambleMaxColumns
	current.thinkingCollapse = true
	current.thinking = true

	idle := scrambleIdleColumnsFor(current.width)
	for current.thinkingWidth > idle {
		before := current.thinkingWidth
		current.advanceThinking()
		if current.thinkingWidth != before-1 {
			t.Fatalf("width = %d, want a single step down from %d",
				current.thinkingWidth, before)
		}
	}
	if current.thinkingCollapse {
		t.Fatal("collapse must end once the initial width is reached")
	}

	current.advanceThinking()
	if current.thinkingWidth <= idle {
		t.Fatalf("width = %d, want it to grow after the collapse finished",
			current.thinkingWidth)
	}
}

// TestScrambleColumnsShowDotsBeforeBirth 验证入场时新列先用同色占位点，过几帧
// 再换成乱码字形。
//
// 占位点必须跟着该列的渐变走：整片占位如果统一用灰色，看起来就像另一套样式。
func TestScrambleColumnsShowDotsBeforeBirth(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.width = 96
	current.running = true
	current.startedAt = time.Now()
	current.thinking = true
	current.thinkingWidth = scrambleMaxColumns
	current.stepStartStep = current.runStep

	status := current.statusView()
	animation := scrambleAnimationFor(
		current.theme.colors.primary,
		current.theme.colors.secondary,
	)
	last := animation.birth[scrambleMaxColumns-1]
	if !strings.Contains(status, last) {
		t.Fatalf("status = %q, want the last column to show %q", status, last)
	}
	if !strings.Contains(ansi.Strip(status), scrambleBirthGlyph) {
		t.Fatalf("status = %q, want placeholder dots", ansi.Strip(status))
	}
	// 占位下划线的颜色要等于该列乱码的颜色（同一渐变档位）。
	frame := animation.frames[0][scrambleMaxColumns-1]
	plainFrame := ansi.Strip(frame)
	glyphColor := lastSGRBefore(last, scrambleBirthGlyph)
	if want := lastSGRBefore(frame, plainFrame); glyphColor != want {
		t.Fatalf(
			"birth color = %q, want the column color %q",
			glyphColor,
			want,
		)
	}
}

// TestScrambleKeepsColumnsAcrossWidthChange 验证宽度变化只截断列，不重排字形。
//
// 收缩时如果不复用同一套帧，每少一列都会按新列数重新生成字形和渐变，
// 整行看起来是闪一下，而不是右边少掉一列。
func TestScrambleKeepsColumnsAcrossWidthChange(t *testing.T) {
	current := testModel(t)
	animation := scrambleAnimationFor(
		current.theme.colors.primary,
		current.theme.colors.secondary,
	)
	if got := len(animation.frames[0]); got != scrambleMaxColumns {
		t.Fatalf("frame width = %d, want the maximum %d", got, scrambleMaxColumns)
	}

	// 帧序号为 3，全部列都已点亮，只比较稳定显示的字形。
	for _, columns := range []int{scrambleIdleColumns, 6, scrambleMaxColumns} {
		// 这里只验证乱码字形与列宽，标签用固定文字代替具体文案。
		status := current.theme.scrambleStatus(
			"label",
			3,
			columns,
			columns,
			0,
		)
		offset := 0
		for column := range columns {
			glyph := animation.frames[3][column]
			index := strings.Index(status[offset:], glyph)
			if index < 0 {
				t.Fatalf("columns = %d, column %d = %q missing from %q",
					columns, column, glyph, status)
			}
			offset += index + len(glyph)
		}
	}
}
