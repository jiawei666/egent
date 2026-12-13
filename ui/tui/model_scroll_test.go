package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/contract"
	"github.com/jiawei666/egent/domain"
)

// newScrollTestModel 构造一个历史高于视口、可以上下滚动的界面。
//
// 输入框固定在底部、不在滚动内容里，所以打字不该改变 transcript 的滚动位置；
// 只有追加内容或发送才把视口带回底部。
func newScrollTestModel(t *testing.T) *model {
	t.Helper()
	m := newModel(context.Background(), nil, domain.Session{}, nil, contract.Options{})
	m.width = 80
	m.height = 12
	m.ready = true
	m.relayout()
	m.composer.Focus()
	m.addUserBlock(strings.Repeat("历史记录行\n", 60), "")
	m.relayout()
	if m.viewport.TotalLineCount() <= m.viewport.Height {
		t.Fatalf(
			"测试内容没有超出一屏：lines=%d height=%d",
			m.viewport.TotalLineCount(),
			m.viewport.Height,
		)
	}
	m.viewport.GotoTop()
	m.scrollToBottom = false
	return m
}

// TestTypingKeepsTranscriptScrollPosition 确认打字不会把翻上去的历史弹回末尾。
func TestTypingKeepsTranscriptScrollPosition(t *testing.T) {
	m := newScrollTestModel(t)

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})

	if got := m.composer.Value(); got != "x" {
		t.Fatalf("输入框内容没有更新：%q", got)
	}
	if m.viewport.YOffset != 0 {
		t.Fatalf("打字后视口被滚动到底部：yoffset=%d", m.viewport.YOffset)
	}
}

// TestRecallKeepsTranscriptScrollPosition 确认翻历史输入同样不动滚动位置。
func TestRecallKeepsTranscriptScrollPosition(t *testing.T) {
	m := newScrollTestModel(t)
	m.inputHistory = []string{"上一条输入"}

	m.Update(tea.KeyMsg{Type: tea.KeyUp})

	if got := m.composer.Value(); got != "上一条输入" {
		t.Fatalf("历史回填没有生效：%q", got)
	}
	if m.viewport.YOffset != 0 {
		t.Fatalf("回填历史后视口被滚动到底部：yoffset=%d", m.viewport.YOffset)
	}
}

// TestSubmitScrollsTranscriptToBottom 确认发送仍然把视口带回底部。
func TestSubmitScrollsTranscriptToBottom(t *testing.T) {
	m := newScrollTestModel(t)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})

	if _, handled := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); !handled {
		t.Fatal("Enter 没有被拦成提交")
	}
	m.Update(deferredSubmitMessage{seq: m.submitSeq})

	if !m.viewport.AtBottom() {
		t.Fatalf("发送后视口没有回到底部：yoffset=%d", m.viewport.YOffset)
	}
}
