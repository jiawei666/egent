package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// goalProbeClient 记录 goal 相关调用，供子命令分发测试断言。
type goalProbeClient struct {
	*slashTestClient
	// calls 记录被调用的 goal 操作方法名。
	calls []string
}

// Goal 记录一次目标查看。
func (c *goalProbeClient) Goal(context.Context, string) (*domain.Goal, error) {
	c.calls = append(c.calls, "Goal")
	return nil, nil
}

// Todos 记录一次清单查看。
func (c *goalProbeClient) Todos(context.Context, string) ([]domain.TodoItem, error) {
	c.calls = append(c.calls, "Todos")
	return nil, nil
}

// PauseGoal 记录一次目标暂停。
func (c *goalProbeClient) PauseGoal(context.Context, string) (*domain.Goal, error) {
	c.calls = append(c.calls, "PauseGoal")
	return nil, nil
}

// ResumeGoal 记录一次目标恢复。
func (c *goalProbeClient) ResumeGoal(context.Context, string) (*domain.Goal, error) {
	c.calls = append(c.calls, "ResumeGoal")
	return nil, nil
}

// CreateGoal 记录一次目标创建请求。
func (c *goalProbeClient) CreateGoal(
	_ context.Context,
	_ string,
	objective string,
) (*domain.Goal, error) {
	c.calls = append(c.calls, "CreateGoal:"+objective)
	return &domain.Goal{Objective: objective, Status: domain.GoalActive}, nil
}

// UpdateGoalObjective 记录一次目标判据替换。
func (c *goalProbeClient) UpdateGoalObjective(
	_ context.Context,
	_ string,
	objective string,
) (*domain.Goal, error) {
	c.calls = append(c.calls, "UpdateGoalObjective:"+objective)
	return &domain.Goal{Objective: objective, Status: domain.GoalActive}, nil
}

// ClearGoal 记录一次目标清除。
func (c *goalProbeClient) ClearGoal(context.Context, string) error {
	c.calls = append(c.calls, "ClearGoal")
	return nil
}

// TestSlashMenuTabCompletesGoalThenShowsSubcommands 验证补全带子命令的系统命令
// 时只在命令后留一个空格，菜单不收起而是换成子命令候选。
func TestSlashMenuTabCompletesGoalThenShowsSubcommands(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("/goal")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	if !current.completeSlashSelection() {
		t.Fatal("completeSlashSelection() = false, want true")
	}
	if got := current.composer.Value(); got != "/goal " {
		t.Fatalf("composer = %q, want %q", got, "/goal ")
	}
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want subcommand menu", current.slashMode)
	}
	menu := ansi.Strip(current.slashMenuView(current.width))
	for _, want := range []string{"/goal", "pause", "resume", "clear"} {
		if !strings.Contains(menu, want) {
			t.Fatalf("slash menu is missing %q:\n%s", want, menu)
		}
	}
}

// TestSlashMenuFiltersSubcommands 验证命令名后的输入过滤子命令候选，
// 补全后整行填好并收起菜单。
func TestSlashMenuFiltersSubcommands(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("/goal p")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	matches := current.matchingSlashCommands()
	if len(matches) != 1 || matches[0].name != "pause" {
		t.Fatalf("subcommand matches = %+v, want only pause", matches)
	}
	if !current.completeSlashSelection() {
		t.Fatal("completeSlashSelection() = false, want true")
	}
	if got := current.composer.Value(); got != "/goal pause " {
		t.Fatalf("composer = %q, want %q", got, "/goal pause ")
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden menu", current.slashMode)
	}
}

// TestSlashMenuDropsSubcommandsOnFreeformArgs 验证子命令后面继续写自由文本时
// 不再挂候选，避免挡住输入。
func TestSlashMenuDropsSubcommandsOnFreeformArgs(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("/goal pause 说明")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	if matches := current.matchingSlashCommands(); len(matches) != 0 {
		t.Fatalf("matches = %+v, want none for freeform args", matches)
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden menu", current.slashMode)
	}
}

// TestSubmitRunsGoalSubcommand 验证回车时把「命令名 + 子命令」当命令执行，
// 不把它当成聊天内容发出去。
func TestSubmitRunsGoalSubcommand(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/goal pause")
	current.composer.CursorEnd()

	drainCommand(current.submit())

	if len(client.calls) != 1 || client.calls[0] != "PauseGoal" {
		t.Fatalf("client calls = %v, want [PauseGoal]", client.calls)
	}
	if len(client.startedTurns) != 0 {
		t.Fatalf("started turns = %d, want 0", len(client.startedTurns))
	}
	if got := current.composer.Value(); got != "" {
		t.Fatalf("composer = %q, want cleared", got)
	}
}

// TestSubmitGoalWithoutArgsShowsGoal 验证只有命令名时仍然走查看分支。
func TestSubmitGoalWithoutArgsShowsGoal(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/goal ")
	current.composer.CursorEnd()

	drainCommand(current.submit())

	if len(client.calls) != 1 || client.calls[0] != "Goal" {
		t.Fatalf("client calls = %v, want [Goal]", client.calls)
	}
}

// TestSubmitGoalWithObjectiveCreatesGoal 验证斜杠 goal 后面接非子命令文本时
// 按目标本身处理，交给 Runtime 建立目标，而不是当成一轮对话发出去。
func TestSubmitGoalWithObjectiveCreatesGoal(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/goal 把同步链路补完")
	current.composer.CursorEnd()

	command := current.submit()
	if command == nil {
		t.Fatal("submit() = nil, want the goal command")
	}
	if message := command(); message != nil {
		current.Update(message)
	}

	if len(client.calls) != 1 || client.calls[0] != "CreateGoal:把同步链路补完" {
		t.Fatalf("client calls = %v, want one CreateGoal with the objective", client.calls)
	}
	if len(client.startedTurns) != 0 {
		t.Fatalf("started turns = %d, want 0 (the goal turn is started by Runtime)", len(client.startedTurns))
	}
	transcript := ansi.Strip(current.transcriptView())
	if !strings.Contains(transcript, "goal created") {
		t.Fatalf("transcript is missing goal created notice:\n%s", transcript)
	}
}

// TestSubmitGoalSubcommandStillWinsOverObjective 验证完全等于子命令的文本仍然
// 执行子命令，不会被当成目标名。
func TestSubmitGoalSubcommandStillWinsOverObjective(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/goal resume")
	current.composer.CursorEnd()

	drainCommand(current.submit())

	if len(client.calls) != 1 || client.calls[0] != "ResumeGoal" {
		t.Fatalf("client calls = %v, want [ResumeGoal]", client.calls)
	}
}

// TestSubmitKeepsSlashLikeTextAsMessage 验证不像系统命令的斜杠文本照旧当消息发出。
func TestSubmitKeepsSlashLikeTextAsMessage(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/tmp/notes 帮我看下")
	current.composer.CursorEnd()

	drainCommand(current.submit())

	if len(client.startedTurns) != 1 {
		t.Fatalf("started turns = %d, want 1", len(client.startedTurns))
	}
}

// TestSkillCompletionKeepsSpaceAndClosesMenu 验证技能补全同样留出空格并收起菜单。
func TestSkillCompletionKeepsSpaceAndClosesMenu(t *testing.T) {
	current := testModel(t)
	current.skillsFor = fixedSkills(newSkillCatalog(t, "demo", "body"))
	current.composer.SetValue("/demo")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	if !current.completeSlashSelection() {
		t.Fatal("completeSlashSelection() = false, want true")
	}
	if got := current.composer.Value(); got != "/demo " {
		t.Fatalf("composer = %q, want %q", got, "/demo ")
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden menu", current.slashMode)
	}
}

// TestSlashSubcommandKeySequence 按真实按键顺序走一遍：输入 / 和命令名、
// Tab 补全出命令和空格、菜单换成子命令、再补全子命令，最后回车执行。
func TestSlashSubcommandKeySequence(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true

	press := func(message tea.KeyMsg) {
		t.Helper()
		updated, _ := current.Update(message)
		current = updated.(*model)
	}
	runes := func(text string) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)}
	}

	press(runes("/"))
	for _, char := range "goal" {
		press(runes(string(char)))
	}
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want command menu after typing /goal", current.slashMode)
	}

	press(tea.KeyMsg{Type: tea.KeyTab})
	if got := current.composer.Value(); got != "/goal " {
		t.Fatalf("composer after Tab = %q, want %q", got, "/goal ")
	}
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want subcommand menu after completing /goal", current.slashMode)
	}

	press(runes("p"))
	matches := current.matchingSlashCommands()
	if len(matches) != 1 || matches[0].name != "pause" {
		t.Fatalf("subcommand matches = %+v, want only pause", matches)
	}
	press(tea.KeyMsg{Type: tea.KeyTab})
	if got := current.composer.Value(); got != "/goal pause " {
		t.Fatalf("composer after second Tab = %q, want %q", got, "/goal pause ")
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden menu", current.slashMode)
	}

	drainCommand(current.submit())
	if len(client.calls) != 1 || client.calls[0] != "PauseGoal" {
		t.Fatalf("client calls = %v, want [PauseGoal]", client.calls)
	}
}

// TestSubmitGoalEditReplacesObjective 验证 /goal edit 后面跟的文本替换完成标准。
func TestSubmitGoalEditReplacesObjective(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/goal edit 先补完同步链路再发版")
	current.composer.CursorEnd()

	command := current.submit()
	if command == nil {
		t.Fatal("submit() = nil, want the goal command")
	}
	if message := command(); message != nil {
		current.Update(message)
	}

	want := "UpdateGoalObjective:先补完同步链路再发版"
	if len(client.calls) != 1 || client.calls[0] != want {
		t.Fatalf("client calls = %v, want [%s]", client.calls, want)
	}
	if len(client.startedTurns) != 0 {
		t.Fatalf("started turns = %d, want 0", len(client.startedTurns))
	}
}

// TestSubmitGoalEditWithoutObjectiveShowsUsage 验证只有 edit 关键字时给出用法提示，
// 不去改判据也不建目标。
func TestSubmitGoalEditWithoutObjectiveShowsUsage(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/goal edit")
	current.composer.CursorEnd()

	command := current.submit()
	if command == nil {
		t.Fatal("submit() = nil, want the goal command")
	}
	if message := command(); message != nil {
		current.Update(message)
	}

	if len(client.calls) != 0 {
		t.Fatalf("client calls = %v, want none", client.calls)
	}
	transcript := ansi.Strip(current.transcriptView())
	if !strings.Contains(transcript, "usage: /goal edit") {
		t.Fatalf("transcript is missing the edit usage:\n%s", transcript)
	}
}

// TestSubmitGoalKeepsMultiWordObjective 验证只有完全等于子命令的文本才执行子命令，
// “clear the cache…” 这类句子仍然是一个目标。
func TestSubmitGoalKeepsMultiWordObjective(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.composer.SetValue("/goal clear the cache before release")
	current.composer.CursorEnd()

	drainCommand(current.submit())

	want := "CreateGoal:clear the cache before release"
	if len(client.calls) != 1 || client.calls[0] != want {
		t.Fatalf("client calls = %v, want [%s]", client.calls, want)
	}
}

// TestGoalCommandCreatesSessionWhenMissing 验证还没有会话时 /goal <一句话>
// 先把会话建起来再建目标，而不是静默丢弃。
func TestGoalCommandCreatesSessionWhenMissing(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionID = ""
	current.sessionReady = false
	current.composer.SetValue("/goal 你好")
	current.composer.CursorEnd()

	// 走真实按键路径：Enter 先延迟提交，到期后才落到 submit。
	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if !current.submitPending {
		t.Fatal("Enter 没有进入待提交状态")
	}
	updated, command := current.Update(deferredSubmitMessage{seq: current.submitSeq})
	current = updated.(*model)
	if command == nil {
		t.Fatal("submit() = nil, want the goal command")
	}
	if message := command(); message != nil {
		updated, _ = current.Update(message)
		current = updated.(*model)
	}

	if current.sessionID == "" {
		t.Fatal("目标命令没有把会话建起来")
	}
	if len(client.createdSessions) != 1 {
		t.Fatalf("created sessions = %d, want 1", len(client.createdSessions))
	}
	if len(client.calls) != 1 || client.calls[0] != "CreateGoal:你好" {
		t.Fatalf("client calls = %v, want [CreateGoal:你好]", client.calls)
	}
	transcript := ansi.Strip(current.transcriptView())
	if !strings.Contains(transcript, "goal created") {
		t.Fatalf("transcript is missing goal created notice:\n%s", transcript)
	}
}

// TestGoalLookupWithoutSessionReportsMissingGoal 验证没有会话时 /goal 只提示
// 没有目标，不为了看一眼而建一个空会话。
func TestGoalLookupWithoutSessionReportsMissingGoal(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionID = ""
	current.sessionReady = false
	current.composer.SetValue("/goal")
	current.composer.CursorEnd()

	command := current.submit()
	if command == nil {
		t.Fatal("submit() = nil, want the goal command")
	}
	if message := command(); message != nil {
		updated, _ := current.Update(message)
		current = updated.(*model)
	}

	if len(client.createdSessions) != 0 {
		t.Fatalf("created sessions = %d, want 0", len(client.createdSessions))
	}
	transcript := ansi.Strip(current.transcriptView())
	if !strings.Contains(transcript, "no goal is set") {
		t.Fatalf("transcript is missing the missing-goal notice:\n%s", transcript)
	}
}

// TestGoalTurnMessageRendersAsNotice 验证 goal 轮次消息显示成一行提示，
// 不把 <goal_turn> 原始标记铺到界面上。
func TestGoalTurnMessageRendersAsNotice(t *testing.T) {
	current := testModel(t)
	current.restoreHistory([]domain.Message{{
		ID:     "msg-goal",
		Role:   domain.RoleUser,
		Parts:  []domain.ContentPart{domain.TextPart{Text: "<goal_turn>\nObjective: 把同步链路补完\nTurn: 3/64\n</goal_turn>"}},
		Source: domain.MessageSource{Kind: domain.MessageSourceGoal},
	}})

	transcript := ansi.Strip(current.transcriptView())
	if !strings.Contains(transcript, "Goal turn 3/64 · 把同步链路补完") {
		t.Fatalf("transcript is missing the goal turn notice:\n%s", transcript)
	}
	if strings.Contains(transcript, "<goal_turn>") {
		t.Fatalf("transcript leaks the raw goal prompt:\n%s", transcript)
	}
}

// TestStepCompletionRefreshesGoal 验证步骤结束时同步一次目标，
// 让模型在轮次中途建立的目标立刻出现在面板上。
func TestStepCompletionRefreshesGoal(t *testing.T) {
	client := &goalProbeClient{slashTestClient: &slashTestClient{manager: newTUITestManager(t)}}
	current := testModel(t)
	current.client = client
	current.sessionID = "session-test"
	current.eventGeneration = 1

	command := current.handleSessionEvent(sessionEvent("turn-1", 1, domain.TurnEvent{
		Type: domain.EventStepCompleted,
	}))
	if command == nil {
		t.Fatal("步骤结束后没有触发目标同步")
	}
	batch, ok := command().(tea.BatchMsg)
	if !ok {
		t.Fatalf("步骤结束后的命令不是批量同步: %T", command())
	}
	synced := map[string]bool{}
	for _, item := range batch {
		if item == nil {
			continue
		}
		switch item().(type) {
		case goalLoadedMessage:
			synced["goal"] = true
		case todoLoadedMessage:
			synced["todo"] = true
		}
	}
	if !synced["goal"] || !synced["todo"] {
		t.Fatalf("步骤结束后的同步 = %v, want goal and todo", synced)
	}
	if len(client.calls) != 2 || client.calls[0] != "Goal" || client.calls[1] != "Todos" {
		t.Fatalf("client calls = %v, want [Goal Todos]", client.calls)
	}
}
