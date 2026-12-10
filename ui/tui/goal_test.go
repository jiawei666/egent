package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// TestGoalBarHiddenWithoutGoal 验证没有目标时不占用固定栏。
func TestGoalBarHiddenWithoutGoal(t *testing.T) {
	current := testModel(t)
	if view := current.goalBarView(); view != "" {
		t.Fatalf("goalBarView() = %q, want empty", view)
	}
}

// TestGoalBarRendersObjectiveAndProgress 验证目标条展示完成标准和轮次进度。
func TestGoalBarRendersObjectiveAndProgress(t *testing.T) {
	current := testModel(t)
	current.goal = &domain.Goal{
		Objective:    "补齐测试并跑通 CI",
		Status:       domain.GoalActive,
		TurnsStarted: 2,
		MaxTurns:     20,
	}
	view := current.goalBarView()
	if !strings.Contains(view, "补齐测试并跑通 CI") {
		t.Fatalf("goalBarView() = %q, want objective", view)
	}
	if !strings.Contains(view, "(2/20 turns)") {
		t.Fatalf("goalBarView() = %q, want the turn counter in parentheses", view)
	}
	if lines := strings.Split(strings.TrimRight(view, "\n"), "\n"); len(lines) != 1 {
		t.Fatalf("goalBarView() has %d lines, want a single line", len(lines))
	}
}

// TestGoalBarShowsBlockedReason 验证阻塞原因单独成行。
func TestGoalBarShowsBlockedReason(t *testing.T) {
	current := testModel(t)
	current.goal = &domain.Goal{
		Objective:     "work",
		Status:        domain.GoalBlocked,
		MaxTurns:      10,
		BlockedReason: "缺少 CI 凭据",
	}
	view := current.goalBarView()
	if !strings.Contains(view, "缺少 CI 凭据") {
		t.Fatalf("goalBarView() = %q, want blocked reason", view)
	}
}

// TestGoalBarMarksCompletedGoal 验证已完成的目标条带状态说明，
// 不再看起来像还在推进。
func TestGoalBarMarksCompletedGoal(t *testing.T) {
	current := testModel(t)
	current.goal = &domain.Goal{
		Objective:    "你好",
		Status:       domain.GoalCompleted,
		TurnsStarted: 1,
		MaxTurns:     64,
	}
	view := ansi.Strip(current.goalBarView())
	if !strings.Contains(view, textGoalBarCompleted) {
		t.Fatalf("goalBarView() = %q, want the completed label", view)
	}
	// 状态由行尾标签的颜色表达，主行不画勾。
	if strings.ContainsAny(view, "●○◐✔✓") {
		t.Fatalf("goalBarView() still draws status glyphs: %q", view)
	}
}

// TestGoalBarHidesTurnsForShortGoal 验证还停在第一轮的目标不展示轮次行。
func TestGoalBarHidesTurnsForShortGoal(t *testing.T) {
	current := testModel(t)
	current.goal = &domain.Goal{
		Objective:    "你好",
		Status:       domain.GoalActive,
		TurnsStarted: 1,
		MaxTurns:     64,
	}
	view := ansi.Strip(current.goalBarView())
	if strings.Contains(view, "turns") {
		t.Fatalf("goalBarView() = %q, want no turn counter on the first turn", view)
	}
	if lines := strings.Split(view, "\n"); len(lines) != 1 {
		t.Fatalf("goalBarView() has %d lines, want a single line", len(lines))
	}
}

// TestGoalBarCarriesNoPlan 验证目标条不再渲染任务清单：清单是独立的一块。
func TestGoalBarCarriesNoPlan(t *testing.T) {
	current := testModel(t)
	current.goal = &domain.Goal{
		Objective:    "把同步链路补完",
		Status:       domain.GoalActive,
		TurnsStarted: 3,
		MaxTurns:     64,
	}
	current.todos = []domain.TodoItem{{Text: "读代码", Status: domain.StepInProgress}}
	view := ansi.Strip(current.goalBarView())
	if strings.Contains(view, "读代码") {
		t.Fatalf("goalBarView() = %q, want no plan items", view)
	}
	if lines := strings.Split(view, "\n"); len(lines) != 1 {
		t.Fatalf("goalBarView() has %d lines, want a single header line", len(lines))
	}
	if !strings.Contains(view, "(3/64 turns)") {
		t.Fatalf("goalBarView() = %q, want the turn counter on the header", view)
	}
}

// TestCompletedGoalLingersThenDismisses 验证完成态目标先留在面板上，
// 停留到点后自动收起，并且同一个版本不会再次弹出。
func TestCompletedGoalLingersThenDismisses(t *testing.T) {
	current := testModel(t)
	current.eventGeneration = 1
	goal := &domain.Goal{
		Objective:    "调研 Agent 框架",
		Status:       domain.GoalCompleted,
		TurnsStarted: 4,
		MaxTurns:     64,
		Revision:     7,
	}

	updated, linger := current.Update(goalLoadedMessage{
		generation: current.eventGeneration,
		goal:       goal,
	})
	current = updated.(*model)
	if linger == nil {
		t.Fatal("完成态目标没有安排收起")
	}
	if current.goalBarView() == "" {
		t.Fatal("完成态目标应当先展示出来")
	}

	// 到点后收起：直接投递到期消息，不真的等满停留时间。
	updated, _ = current.Update(goalCompletedMessage{revision: 7})
	current = updated.(*model)
	if current.goal != nil {
		t.Fatalf("goal = %+v, want dismissed after the linger time", current.goal)
	}
	if current.goalBarView() != "" {
		t.Fatal("收起之后面板应为空")
	}

	// 同一版本再次同步（步骤结束）时不该重新弹出。
	updated, _ = current.Update(goalLoadedMessage{
		generation: current.eventGeneration,
		goal:       goal,
	})
	current = updated.(*model)
	if current.goal != nil {
		t.Fatalf("goal = %+v, want the dismissed revision to stay hidden", current.goal)
	}
}

// TestActiveGoalDoesNotLinger 验证进行中的目标不会安排收起。
func TestActiveGoalDoesNotLinger(t *testing.T) {
	current := testModel(t)
	current.eventGeneration = 1
	updated, linger := current.Update(goalLoadedMessage{
		generation: current.eventGeneration,
		goal: &domain.Goal{
			Objective: "work",
			Status:    domain.GoalActive,
			MaxTurns:  64,
			Revision:  3,
		},
	})
	current = updated.(*model)
	if linger != nil {
		t.Fatal("进行中的目标不应安排收起")
	}
	if current.goalBarView() == "" {
		t.Fatal("进行中的目标应当展示")
	}
}

// TestGoalMissingNoticeOnlyOnExplicitView 验证"没有目标"只回应用户的 /goal 查看。
//
// 后台刷新（打开会话、步末、轮末）每步都会读一次目标，读不到就提示的话，
// transcript 会被这行提示不断刷出来。
func TestGoalMissingNoticeOnlyOnExplicitView(t *testing.T) {
	current := testModel(t)
	current.eventGeneration = 1

	// 后台刷新：不该产生提示块。
	updated, _ := current.Update(goalLoadedMessage{generation: 1})
	current = updated.(*model)
	if view := ansi.Strip(current.transcriptView()); strings.Contains(view, textGoalMissingNotice) {
		t.Fatalf("后台刷新产生了提示:\n%s", view)
	}

	// 用户显式 /goal 查看：必须有一句说明。
	updated, _ = current.Update(goalLoadedMessage{generation: 1, report: true})
	current = updated.(*model)
	if view := ansi.Strip(current.transcriptView()); !strings.Contains(view, textGoalMissingNotice) {
		t.Fatalf("显式查看没有提示:\n%s", view)
	}
}

// TestGoalBarClearsOnSessionSwitch 验证切换会话时先清掉上一个会话的目标。
//
// 目标按会话存储：不等异步查询回填，旧目标会短暂甚至（查询失败时）一直挂在
// 新会话的固定栏上。
func TestGoalBarClearsOnSessionSwitch(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.sessionID = "session-old"
	current.goal = &domain.Goal{Objective: "上一个会话的目标", Status: domain.GoalActive, MaxTurns: 10}
	current.goalDismissedRevision = 3
	t.Cleanup(current.close)

	updated, _ := current.Update(sessionResumedMessage{
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{ID: "session-new", Title: "新会话"},
		},
		entry: runtime.SessionEntry{Session: domain.Session{ID: "session-new"}},
	})
	current = updated.(*model)

	if current.goal != nil {
		t.Fatalf("goal = %+v, want cleared before the reload", current.goal)
	}
	if current.goalDismissedRevision != 0 {
		t.Fatalf("goalDismissedRevision = %d, want reset", current.goalDismissedRevision)
	}
	if view := current.goalBarView(); view != "" {
		t.Fatalf("goalBarView() = %q, want empty after switching", view)
	}
}

// TestGoalBarClearsOnClearSession 验证 /clear 后不再显示上一个会话的目标。
func TestGoalBarClearsOnClearSession(t *testing.T) {
	current := testModel(t)
	current.goal = &domain.Goal{Objective: "上一个会话的目标", Status: domain.GoalActive, MaxTurns: 10}

	current.startNewSession()

	if current.goal != nil {
		t.Fatalf("goal = %+v, want cleared on a new session", current.goal)
	}
}
