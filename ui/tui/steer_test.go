package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// runningSteerModel 返回一个正在运行指定轮次的界面模型。
func runningSteerModel(t *testing.T, turnID string) *model {
	t.Helper()
	current := testModel(t)
	current.sessionReady = true
	current.running = true
	current.activeTurnID = turnID
	current.composer.SetValue("steer text")
	return current
}

// TestSteerStaysPendingUntilInjected 验证插话先停在输入框上方，
// 收到注入事件后才落成普通用户块。
func TestSteerStaysPendingUntilInjected(t *testing.T) {
	forceTrueColor(t)
	current := runningSteerModel(t, "turn-a")
	blocksBefore := len(current.blocks)

	if command := current.submit(); command == nil {
		t.Fatal("submit() returned no command while a turn is running")
	}
	if len(current.pendingSteers) != 1 {
		t.Fatalf("pending steers = %d, want 1", len(current.pendingSteers))
	}
	if len(current.blocks) != blocksBefore {
		t.Fatalf("transcript blocks changed before injection happened")
	}
	pending := ansi.Strip(current.pendingSteerView())
	label := "[" + textPendingSteerLabel + "]"
	if !strings.Contains(pending, label) ||
		!strings.Contains(pending, "steer text") {
		t.Fatalf("pending view = %q, want %q plus the pending text", pending, label)
	}
	if strings.Contains(pending, textPendingSteerFailed) {
		t.Fatalf("pending view = %q, want no failure marker", pending)
	}

	message := userMessage("steer text", nil)
	current.handleSessionEvent(runtime.SessionEvent{
		SessionID: current.sessionID,
		Event: domain.TurnEvent{
			Type:    domain.EventInputInjected,
			TurnID:  "turn-a",
			Message: &message,
		},
	})

	if len(current.pendingSteers) != 0 {
		t.Fatalf("pending steers = %d, want committed", len(current.pendingSteers))
	}
	if current.pendingSteerView() != "" {
		t.Fatalf("pending view = %q, want empty after injection", current.pendingSteerView())
	}
	if len(current.blocks) != blocksBefore+1 {
		t.Fatalf("transcript blocks = %d, want one more user block", len(current.blocks))
	}
	last := current.blocks[len(current.blocks)-1]
	if last.kind != blockUser || !strings.Contains(last.text, "steer text") {
		t.Fatalf("committed block = %#v, want the steer as a user block", last)
	}
}

// TestSteerCommitsWhenNextTurnStarts 验证 Runtime 把遗留插话升级成新轮次时，
// 新轮次开始就把待插入输入落成普通用户块。
func TestSteerCommitsWhenNextTurnStarts(t *testing.T) {
	forceTrueColor(t)
	current := runningSteerModel(t, "turn-a")
	current.submit()

	current.handleSessionEvent(runtime.SessionEvent{
		SessionID: current.sessionID,
		Event: domain.TurnEvent{
			Type:   domain.EventTurnStarted,
			TurnID: "turn-b",
		},
	})

	if len(current.pendingSteers) != 0 {
		t.Fatalf("pending steers = %d, want committed on the follow-up turn",
			len(current.pendingSteers))
	}
	last := current.blocks[len(current.blocks)-1]
	if last.kind != blockUser || !strings.Contains(last.text, "steer text") {
		t.Fatalf("committed block = %#v, want the steer as a user block", last)
	}
}

// TestSteerFailureKeepsTextOutOfTranscript 验证注入失败时插话不会显示成正常输入。
func TestSteerFailureKeepsTextOutOfTranscript(t *testing.T) {
	forceTrueColor(t)
	current := runningSteerModel(t, "turn-a")
	blocksBefore := len(current.blocks)
	current.submit()

	current.handleActionDone(actionDoneMessage{
		kind:   actionInterject,
		turnID: "turn-a",
		err:    errors.New("turn is not running"),
	})

	if len(current.pendingSteers) != 1 || !current.pendingSteers[0].failed {
		t.Fatalf("pending steers = %#v, want one failed pending input", current.pendingSteers)
	}
	pending := ansi.Strip(current.pendingSteerView())
	if !strings.Contains(pending, textPendingSteerFailed) {
		t.Fatalf("pending view = %q, want the failed label", pending)
	}
	for _, block := range current.blocks[blocksBefore:] {
		if block.kind == blockUser && strings.Contains(block.text, "steer text") {
			t.Fatalf("failed steer leaked into the transcript: %#v", block)
		}
	}
}

// TestCancelResubmitsPendingSteer 验证按 Esc 取消轮次后，未插入的插话
// 会自动成为一个新轮次，而不是被丢弃。
func TestCancelResubmitsPendingSteer(t *testing.T) {
	forceTrueColor(t)
	current := runningSteerModel(t, "turn-a")
	current.submit()

	command := current.handleActionDone(actionDoneMessage{
		kind:   actionCancel,
		turnID: "turn-a",
	})
	if command == nil {
		t.Fatal("cancel did not resubmit the pending steer")
	}
	if len(current.pendingSteers) != 1 {
		t.Fatalf("pending steers = %d, want the steer kept until the new turn starts",
			len(current.pendingSteers))
	}
	if !current.running || !current.starting {
		t.Fatalf("running = %v starting = %v, want a new turn starting",
			current.running, current.starting)
	}
	for _, block := range current.blocks {
		if block.kind == blockUser && strings.Contains(block.text, "steer text") {
			t.Fatalf("steer was committed before the new turn started: %#v", block)
		}
	}
}

// TestTurnFailedResubmitsPendingSteer 验证轮次失败时同样重发未插入的插话。
func TestTurnFailedResubmitsPendingSteer(t *testing.T) {
	forceTrueColor(t)
	current := runningSteerModel(t, "turn-a")
	current.submit()

	if command := current.handleSessionEvent(runtime.SessionEvent{
		SessionID: current.sessionID,
		Event: domain.TurnEvent{
			Type:   domain.EventTurnFailed,
			TurnID: "turn-a",
			Err:    errors.New("model failed"),
		},
	}); command == nil {
		t.Fatal("failed turn did not resubmit the pending steer")
	}
	if len(current.pendingSteers) != 1 {
		t.Fatalf("pending steers = %d, want 1", len(current.pendingSteers))
	}
	if !current.running || !current.starting {
		t.Fatalf("running = %v starting = %v, want a new turn starting",
			current.running, current.starting)
	}
}
