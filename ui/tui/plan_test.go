package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
	"github.com/muesli/termenv"
)

// TestPlanHiddenWithoutItems 验证没有清单时不占用固定栏。
func TestPlanHiddenWithoutItems(t *testing.T) {
	current := testModel(t)
	if view := current.planView(); view != "" {
		t.Fatalf("planView() = %q, want empty", view)
	}
}

// TestPlanDistinguishesItemStates 验证三种状态各有自己的标记和明暗。
func TestPlanDistinguishesItemStates(t *testing.T) {
	// 测试环境默认不启用 ANSI，先强制 TrueColor 才能观察到删除线。
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(profile)

	current := testModel(t)
	current.todos = []domain.TodoItem{
		{Text: "读 handler", Status: domain.StepDone},
		{Text: "补用例", Status: domain.StepInProgress},
		{Text: "跑 go test", Status: domain.StepPending},
	}
	view := current.planView()
	// 删除线会按字符插入 ANSI 序列，文本断言先剥掉样式。
	plain := ansi.Strip(view)
	for _, want := range []string{"读 handler", "补用例", "跑 go test"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("planView() is missing %q:\n%s", want, plain)
		}
	}
	// 状态用方括号里的一个字符表示，不做转圈。
	for _, want := range []string{"[x] 读 handler", "[~] 补用例", "[ ] 跑 go test"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("planView() is missing the %q marker:\n%s", want, plain)
		}
	}
	if strings.ContainsAny(plain, "•⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏") {
		t.Fatalf("planView() still draws bullets or spinner frames:\n%s", plain)
	}
	// 完成的条目靠删除线加置灰区分（SGR 9）。
	if !strings.Contains(view, ";9m") {
		t.Fatalf("completed item has no strikethrough:\n%q", view)
	}
}

// planItems 构造 count 条清单，第 focus 条（1 起，0 表示没有）是进行中。
func planItems(count int, focus int) []domain.TodoItem {
	items := make([]domain.TodoItem, 0, count)
	for index := 1; index <= count; index++ {
		status := domain.StepPending
		switch {
		case index < focus:
			status = domain.StepDone
		case index == focus:
			status = domain.StepInProgress
		}
		items = append(items, domain.TodoItem{
			Text:   fmt.Sprintf("item %d", index),
			Status: status,
		})
	}
	return items
}

// TestPlanWindowFollowsFocus 验证窗口跟着进行中的条目走，不留"还有几条"的行。
func TestPlanWindowFollowsFocus(t *testing.T) {
	current := testModel(t)
	current.todos = planItems(12, 7)
	view := ansi.Strip(current.planView())
	lines := strings.Split(view, "\n")
	if len(lines) > 1+maxPlanLines {
		t.Fatalf("planView() has %d lines, want a bounded block", len(lines))
	}
	if strings.Contains(view, "more") {
		t.Fatalf("planView() still draws an overflow hint:\n%s", view)
	}
	// 进行中的那条落在窗口第一行：模型完成一条，窗口就往下走一条。
	if !strings.Contains(lines[1], "[~] item 7") {
		t.Fatalf("first plan line = %q, want the in_progress item", lines[1])
	}
	if !strings.Contains(lines[maxPlanLines], "item 11") {
		t.Fatalf("last plan line = %q, want the window to end at item 11", lines[maxPlanLines])
	}
}

// TestPlanWindowSticksToTheEnd 验证进行中的条目贴近末尾时窗口贴住末尾。
func TestPlanWindowSticksToTheEnd(t *testing.T) {
	current := testModel(t)
	current.todos = planItems(12, 12)
	view := ansi.Strip(current.planView())
	if !strings.Contains(view, "[~] item 12") {
		t.Fatalf("planView() is missing the in_progress item:\n%s", view)
	}
	lines := strings.Split(view, "\n")
	if !strings.Contains(lines[1], "item 8") {
		t.Fatalf("first plan line = %q, want the window clamped to the tail", lines[1])
	}
}

// TestPlanScrollsLongList 验证用户可以手动滚动，滚到两端会夹住。
func TestPlanScrollsLongList(t *testing.T) {
	current := testModel(t)
	current.todos = planItems(12, 1)
	top := ansi.Strip(current.planView())
	if !strings.Contains(top, "item 1") || strings.Contains(top, "item 12") {
		t.Fatalf("planView() starts at the wrong window:\n%s", top)
	}

	current.planScroll(1)
	if !strings.Contains(ansi.Strip(current.planView()), "item 2") {
		t.Fatal("planScroll(1) did not move the window down")
	}

	for range 20 {
		current.planScroll(1)
	}
	bottom := ansi.Strip(current.planView())
	if !strings.Contains(bottom, "item 12") {
		t.Fatalf("planView() did not reach the last item:\n%s", bottom)
	}
	if strings.Contains(bottom, "item 1\n") {
		t.Fatalf("planView() kept the first item in the window:\n%s", bottom)
	}

	for range 20 {
		current.planScroll(-1)
	}
	if !strings.Contains(ansi.Strip(current.planView()), "item 1") {
		t.Fatal("planScroll(-1) did not move back to the head")
	}
}

// TestPlanPanelWheelScrollsItems 验证滚轮落在清单块上时滚动条目，且不动 transcript。
func TestPlanPanelWheelScrollsItems(t *testing.T) {
	current := testModel(t)
	current.todos = planItems(12, 1)
	current.relayout()

	// 固定栏第一行是空行，没有目标条时第二行起就是清单块。
	y := current.viewportRows() + 2
	before := current.viewport.YOffset
	command := current.handleMouse(tea.MouseMsg{
		Button: tea.MouseButtonWheelDown,
		Action: tea.MouseActionPress,
		X:      8,
		Y:      y,
	})
	if command != nil {
		t.Fatalf("wheel on the plan block returned a viewport command")
	}
	if current.viewport.YOffset != before {
		t.Fatalf("wheel on the plan block scrolled the transcript")
	}
	if !strings.Contains(ansi.Strip(current.planView()), "item 2") {
		t.Fatal("wheel on the plan block did not scroll its items")
	}
}

// TestPlanPanelWheelNeverFallsThrough 验证清单滚到头之后滚轮也不会传给 transcript。
func TestPlanPanelWheelNeverFallsThrough(t *testing.T) {
	current := testModel(t)
	// 条目少于窗口：清单根本没有可滚的余量。
	current.todos = planItems(3, 2)
	current.relayout()

	y := current.viewportRows() + 2
	before := current.viewport.YOffset
	command := current.handleMouse(tea.MouseMsg{
		Button: tea.MouseButtonWheelDown,
		Action: tea.MouseActionPress,
		X:      8,
		Y:      y,
	})
	if command != nil {
		t.Fatalf("wheel on a short plan returned a viewport command")
	}
	if current.viewport.YOffset != before {
		t.Fatal("滚不动清单时滚轮落到了 transcript 上")
	}
}

// TestPlanMarkersDoNotAnimate 验证清单标记不随动画相位变化：它只表达状态。
func TestPlanMarkersDoNotAnimate(t *testing.T) {
	current := testModel(t)
	current.todos = []domain.TodoItem{{Text: "补用例", Status: domain.StepInProgress}}
	for _, phase := range []int{0, 3, 7} {
		current.runStep = phase
		view := ansi.Strip(current.planView())
		if !strings.Contains(view, "[~] 补用例") {
			t.Fatalf("phase %d: planView() = %q, want a static marker", phase, view)
		}
	}
}

// TestPlanLoadsOnToolResult 验证 todo_write 结束后清单立刻同步到界面。
func TestPlanLoadsOnToolResult(t *testing.T) {
	current := testModel(t)
	current.eventGeneration = 1
	updated, command := current.Update(todoLoadedMessage{
		generation: 1,
		todos: []domain.TodoItem{
			{Text: "读代码", Status: domain.StepInProgress},
		},
	})
	current = updated.(*model)
	if command != nil {
		t.Fatalf("todoLoadedMessage returned a command")
	}
	if !strings.Contains(ansi.Strip(current.planView()), "读代码") {
		t.Fatalf("planView() = %q, want the loaded item", current.planView())
	}
}

// TestPlanClearsOnNewTurn 验证新一轮开始时清单清空，窗口回到自动跟随。
func TestPlanClearsOnNewTurn(t *testing.T) {
	current := testModel(t)
	current.eventGeneration = 1
	current.todos = []domain.TodoItem{{Text: "上一轮的事", Status: domain.StepDone}}
	current.planManual = true
	current.planOffset = 3
	current.handleSessionEvent(sessionEvent(
		"turn-1",
		1,
		domain.TurnEvent{Type: domain.EventTurnStarted},
	))
	if current.todos != nil {
		t.Fatalf("todos = %+v, want cleared on the new turn", current.todos)
	}
	if current.planManual || current.planOffset != 0 {
		t.Fatalf("plan window = (%v, %d), want auto-follow", current.planManual, current.planOffset)
	}
}

// TestPlanClearsOnClearSession 验证 /clear 回到新会话时立刻丢掉上一个会话的清单。
//
// 清单按会话存储：新会话还没有任何清单，留着旧清单会让人以为新会话继承了上
// 一个会话的计划，直到下一轮开始才消失。
func TestPlanClearsOnClearSession(t *testing.T) {
	current := testModel(t)
	current.todos = planItems(3, 2)
	current.planManual = true
	current.planOffset = 1

	current.startNewSession()

	if current.todos != nil {
		t.Fatalf("todos = %+v, want cleared on a new session", current.todos)
	}
	if current.planManual || current.planOffset != 0 {
		t.Fatalf("plan window = (%v, %d), want auto-follow", current.planManual, current.planOffset)
	}
	if view := current.planView(); view != "" {
		t.Fatalf("planView() = %q, want empty on a new session", view)
	}
}

// TestPlanClearsOnSessionSwitch 验证切到别的会话时同步清掉上一份清单，
// 不等异步查询回填——查询失败时旧清单会一直挂在新会话上。
func TestPlanClearsOnSessionSwitch(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.sessionID = "session-old"
	current.todos = planItems(3, 2)
	current.planManual = true
	current.planOffset = 1
	t.Cleanup(current.close)

	updated, _ := current.Update(sessionResumedMessage{
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{ID: "session-new", Title: "新会话"},
		},
		entry: runtime.SessionEntry{Session: domain.Session{ID: "session-new"}},
	})
	current = updated.(*model)

	if current.todos != nil {
		t.Fatalf("todos = %+v, want cleared before the reload", current.todos)
	}
	if current.planManual || current.planOffset != 0 {
		t.Fatalf("plan window = (%v, %d), want auto-follow", current.planManual, current.planOffset)
	}
}
