package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jiawei666/egent/domain"
)

// TestSubmitBlockedWhileCompacting 验证压缩进行中提交消息被拦下，草稿保留。
func TestSubmitBlockedWhileCompacting(t *testing.T) {
	current := testModel(t)
	client := &slashTestClient{}
	current.client = client
	current.sessionReady = true
	current.sessionID = "session-1"
	current.compacting = true
	current.composer.SetValue("再改一处")

	if command := current.submit(); command != nil {
		t.Fatal("submit() returned a command while compaction was running")
	}
	if len(client.startedTurns) != 0 {
		t.Fatalf("started turns = %d, want 0", len(client.startedTurns))
	}
	if !strings.Contains(plainTranscript(current), textCompactingNotice) {
		t.Fatalf(
			"transcript = %q, want compacting notice",
			plainTranscript(current),
		)
	}
	if got := current.composer.Value(); got != "再改一处" {
		t.Fatalf("composer = %q, want draft kept", got)
	}
}

// TestCompactCommandMarksCompacting 验证压缩开始后置位并在状态栏显示。
func TestCompactCommandMarksCompacting(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.sessionID = "session-1"
	current.composer.SetValue("/compact")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("compact command returned nil command")
	}
	if !current.compacting {
		t.Fatal("compacting flag must be set while the command runs")
	}
	if status := current.statusText(80); !strings.Contains(status, textStatusCompacting) {
		t.Fatalf("status = %q, want compacting status", status)
	}
	if result := compactionResult(t, command); result.compaction != nil {
		t.Fatalf("compaction = %#v, want the test client failure", result.compaction)
	}
}

// TestCompactCommandIgnoresRepeatWhileCompacting 验证压缩中再次触发不会重复发起。
func TestCompactCommandIgnoresRepeatWhileCompacting(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.sessionID = "session-1"
	current.compacting = true

	if command := current.compactCommand(); command != nil {
		t.Fatal("compactCommand() must not start a second compaction")
	}
	block := current.findBlock("notice:compact")
	if block == nil || block.text != textCompactingNotice {
		t.Fatalf("notice = %#v, want compacting notice", block)
	}
}

// TestCompactionDoneClearsCompacting 验证压缩结果返回后清掉压缩中状态。
func TestCompactionDoneClearsCompacting(t *testing.T) {
	current := testModel(t)
	current.compacting = true

	updated, _ := current.Update(compactionDoneMessage{
		compaction: &domain.ContextCompaction{
			ShadowedMessageIDs: []string{"a", "b"},
			BeforeTokens:       9_000,
			AfterTokens:        1_200,
		},
	})
	current = updated.(*model)

	if current.compacting {
		t.Fatal("compacting flag must be cleared after the result arrives")
	}
	if status := current.statusText(80); strings.Contains(status, textStatusCompacting) {
		t.Fatalf("status = %q, want compacting status cleared", status)
	}
}
