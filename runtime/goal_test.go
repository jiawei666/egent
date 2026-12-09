package runtime

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// fakeGoalRepository 是并发安全的内存 goal 仓储。
type fakeGoalRepository struct {
	// mu 保护 goals 的并发读写。
	mu sync.Mutex
	// goals 按会话保存目标。
	goals map[string]domain.Goal
}

// Get 读取会话目标。
func (r *fakeGoalRepository) Get(
	_ context.Context,
	sessionID string,
) (*domain.Goal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	goal, ok := r.goals[sessionID]
	if !ok {
		return nil, nil
	}
	return &goal, nil
}

// Create 保存新目标。
func (r *fakeGoalRepository) Create(_ context.Context, goal domain.Goal) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.goals[goal.SessionID]; ok {
		return apperrors.ErrStorageGoalExists
	}
	goal.Revision = 1
	r.goals[goal.SessionID] = goal
	return nil
}

// Update 以版本为条件替换目标。
func (r *fakeGoalRepository) Update(
	_ context.Context,
	goal domain.Goal,
) (domain.Goal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.goals[goal.SessionID]
	if !ok {
		return domain.Goal{}, apperrors.ErrStorageNotFound
	}
	if current.Revision != goal.Revision {
		return domain.Goal{}, apperrors.ErrStorageGoalStale
	}
	goal.Revision++
	r.goals[goal.SessionID] = goal
	return goal, nil
}

// Delete 删除目标。
func (r *fakeGoalRepository) Delete(_ context.Context, sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.goals, sessionID)
	return nil
}

// BeginTurn 原子递增轮次。
func (r *fakeGoalRepository) BeginTurn(
	_ context.Context,
	sessionID string,
	_ time.Time,
) (domain.Goal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	goal, ok := r.goals[sessionID]
	if !ok {
		return domain.Goal{}, apperrors.ErrStorageNotFound
	}
	if goal.Status != domain.GoalActive {
		return domain.Goal{}, apperrors.ErrStorageGoalStale
	}
	if goal.TurnsStarted >= goal.MaxTurns {
		return domain.Goal{}, apperrors.ErrStorageGoalTurnLimit
	}
	goal.TurnsStarted++
	goal.Revision++
	r.goals[sessionID] = goal
	return goal, nil
}

// waitForCondition 轮询直到条件成立或超时。
func waitForCondition(t *testing.T, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not met before timeout")
}

// TestGoalContinuationStartsAndStopsAtLimit 验证目标在轮次结束后自动续行，
// 并在用尽上限时被标记为 blocked。
func TestGoalContinuationStartsAndStopsAtLimit(t *testing.T) {
	sessions := &fakeSessionRepository{sessions: map[string]domain.Session{}}
	messages := &fakeMessageRepository{}
	goals := &fakeGoalRepository{goals: map[string]domain.Goal{
		"session-goal": {
			SessionID: "session-goal",
			Objective: "把测试补完",
			Status:    domain.GoalActive,
			MaxTurns:  1,
			Revision:  1,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		},
	}}
	manager := NewManagerWithRepositories(sessions, messages, nil, nil, goals, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-goal", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-goal",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("补完测试")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := handle.Wait(ctx); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	// 第一轮结束后应自动开第二轮，并且第二轮结束发现轮次耗尽后阻塞。
	waitForCondition(t, 3*time.Second, func() bool {
		goal, err := goals.Get(context.Background(), "session-goal")
		return err == nil && goal != nil && goal.Status == domain.GoalBlocked
	})

	goal, err := goals.Get(context.Background(), "session-goal")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if goal.TurnsStarted != 1 {
		t.Fatalf("TurnsStarted = %d, want 1", goal.TurnsStarted)
	}
	if goal.BlockedReason == "" {
		t.Fatal("blocked goal is missing a reason")
	}

	snapshot, err := manager.LoadSession(context.Background(), "session-goal")
	if err != nil {
		t.Fatalf("LoadSession() error = %v", err)
	}
	found := false
	for _, message := range snapshot.Messages {
		if message.Source.Kind == domain.MessageSourceGoal {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("session history has no goal-round message")
	}
}

// TestGoalContinuationYieldsToHumanInput 验证人类插话优先于目标续行。
func TestGoalContinuationYieldsToHumanInput(t *testing.T) {
	sessions := &fakeSessionRepository{sessions: map[string]domain.Session{}}
	messages := &fakeMessageRepository{}
	goals := &fakeGoalRepository{goals: map[string]domain.Goal{
		"session-goal": {
			SessionID: "session-goal",
			Objective: "work",
			Status:    domain.GoalActive,
			MaxTurns:  1,
			Revision:  1,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		},
	}}
	manager := NewManagerWithRepositories(sessions, messages, nil, nil, goals, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-goal", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-goal",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("先回答一个问题")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	if err := manager.Interject(context.Background(), InterjectRequest{
		TurnID: handle.Info().TurnID,
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("追加的人类输入")},
		},
		Target: domain.InboxNextTurn,
	}); err != nil {
		t.Fatalf("Interject() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := handle.Wait(ctx); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	// 人类输入续的那一轮不消耗 goal 预算：goal 消息只能出现在它之后。
	waitForCondition(t, 3*time.Second, func() bool {
		goal, err := goals.Get(context.Background(), "session-goal")
		return err == nil && goal != nil && goal.Status == domain.GoalBlocked
	})
	snapshot, err := manager.LoadSession(context.Background(), "session-goal")
	if err != nil {
		t.Fatalf("LoadSession() error = %v", err)
	}
	humanIndex := -1
	goalIndex := -1
	for index, message := range snapshot.Messages {
		if message.Source.Kind == domain.MessageSourceUser {
			for _, part := range message.Parts {
				if text, ok := part.(domain.TextPart); ok && text.Text == "追加的人类输入" {
					humanIndex = index
				}
			}
		}
		if message.Source.Kind == domain.MessageSourceGoal {
			goalIndex = index
		}
	}
	if humanIndex < 0 {
		t.Fatal("session history is missing the interjected human message")
	}
	if goalIndex < 0 {
		t.Fatal("session history is missing the goal-round message")
	}
	if humanIndex > goalIndex {
		t.Fatalf("goal turn at %d started before human input at %d", goalIndex, humanIndex)
	}
}

// TestGoalContinuationWithoutGoalDoesNothing 验证没有目标时轮次结束后不续行。
func TestGoalContinuationWithoutGoalDoesNothing(t *testing.T) {
	sessions := &fakeSessionRepository{sessions: map[string]domain.Session{}}
	messages := &fakeMessageRepository{}
	goals := &fakeGoalRepository{goals: map[string]domain.Goal{}}
	manager := NewManagerWithRepositories(sessions, messages, nil, nil, goals, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-plain", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-plain",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("普通问题")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := handle.Wait(ctx); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	// 给潜在的续行留出窗口，再确认没有第二轮。
	time.Sleep(100 * time.Millisecond)
	snapshot, err := manager.LoadSession(context.Background(), "session-plain")
	if err != nil {
		t.Fatalf("LoadSession() error = %v", err)
	}
	for _, message := range snapshot.Messages {
		if message.Source.Kind == domain.MessageSourceGoal {
			t.Fatalf("session without a goal got a goal turn: %+v", message)
		}
	}
	if len(snapshot.Messages) == 0 {
		t.Fatal("session history is empty")
	}
}

// TestGoalContinuationSkipsInactiveGoal 验证暂停、阻塞和完成的目标都不续行。
func TestGoalContinuationSkipsInactiveGoal(t *testing.T) {
	for _, status := range []domain.GoalStatus{
		domain.GoalPaused,
		domain.GoalBlocked,
		domain.GoalCompleted,
	} {
		t.Run(string(status), func(t *testing.T) {
			sessions := &fakeSessionRepository{sessions: map[string]domain.Session{}}
			messages := &fakeMessageRepository{}
			goals := &fakeGoalRepository{goals: map[string]domain.Goal{
				"session-goal": {
					SessionID:     "session-goal",
					Objective:     "work",
					Status:        status,
					MaxTurns:      10,
					BlockedReason: "已经停下",
					Revision:      1,
					CreatedAt:     time.Now(),
					UpdatedAt:     time.Now(),
				},
			}}
			manager := NewManagerWithRepositories(sessions, messages, nil, nil, goals, nil)
			if err := manager.RegisterAgent(AgentRegistration{
				Type:  domain.AgentTypeMain,
				Agent: newRuntimeTestAgent(t, fakeLLM{}),
			}); err != nil {
				t.Fatalf("RegisterAgent() error = %v", err)
			}
			createRuntimeTestSession(t, manager, "session-goal", domain.AgentTypeMain)

			handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
				SessionID: "session-goal",
				Input: domain.TurnInput{
					Messages: []domain.Message{userMessage("普通问题")},
				},
			})
			if err != nil {
				t.Fatalf("StartTurn() error = %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := handle.Wait(ctx); err != nil {
				t.Fatalf("Wait() error = %v", err)
			}

			time.Sleep(100 * time.Millisecond)
			goal, err := goals.Get(context.Background(), "session-goal")
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if goal.TurnsStarted != 0 {
				t.Fatalf("TurnsStarted = %d, want 0 for %s goal", goal.TurnsStarted, status)
			}
			if goal.Status != status {
				t.Fatalf("Status = %s, want %s unchanged", goal.Status, status)
			}
		})
	}
}

// TestGoalTurnPromptCarriesObjective 验证续行提示携带目标和轮次。
//
// 计划不在提示词里：每轮由 todo_write 重新写，目标只负责"要达成什么"。
func TestGoalTurnPromptCarriesObjective(t *testing.T) {
	prompt := goalTurnPrompt(domain.Goal{
		Objective:    "补齐测试并跑通 CI",
		TurnsStarted: 2,
		MaxTurns:     20,
	})
	for _, want := range []string{
		"Objective: 补齐测试并跑通 CI",
		"Turn: 2/20",
		"update_goal with action complete",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt is missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "Steps:") || strings.Contains(prompt, "todo_write") {
		t.Fatalf("prompt carries the plan:\n%s", prompt)
	}
}

// TestCreateGoalStartsFirstGoalTurn 验证直接建立目标会立刻把目标交给模型，
// 目标轮次以 goal 来源写进会话历史。
func TestCreateGoalStartsFirstGoalTurn(t *testing.T) {
	sessions := &fakeSessionRepository{sessions: map[string]domain.Session{}}
	messages := &fakeMessageRepository{}
	goals := &fakeGoalRepository{goals: map[string]domain.Goal{}}
	manager := NewManagerWithRepositories(sessions, messages, nil, nil, goals, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-goal", domain.AgentTypeMain)

	goal, err := manager.CreateGoal(context.Background(), "session-goal", "把同步链路补完")
	if err != nil {
		t.Fatalf("CreateGoal() error = %v", err)
	}
	if goal.Objective != "把同步链路补完" {
		t.Fatalf("Objective = %q, want the requested objective", goal.Objective)
	}
	if goal.Status != domain.GoalActive {
		t.Fatalf("Status = %q, want active", goal.Status)
	}
	if goal.MaxTurns != domain.DefaultGoalMaxTurns {
		t.Fatalf("MaxTurns = %d, want %d", goal.MaxTurns, domain.DefaultGoalMaxTurns)
	}

	// 第一轮应当已经开始：会话历史里出现目标来源的消息。
	waitForCondition(t, 3*time.Second, func() bool {
		snapshot, loadErr := manager.LoadSession(context.Background(), "session-goal")
		if loadErr != nil {
			return false
		}
		for _, message := range snapshot.Messages {
			if message.Source.Kind == domain.MessageSourceGoal {
				return true
			}
		}
		return false
	})

	// 目标会一直续行到上限，测试结束前清掉，避免留下后台轮次。
	if err := manager.ClearGoal(context.Background(), "session-goal"); err != nil {
		t.Fatalf("ClearGoal() error = %v", err)
	}
}

// TestCreateGoalReplacesFinishedGoal 验证已完成或已阻塞的目标不挡住新目标。
//
// 仓储每会话只留一条记录，结束的目标如果继续占着这条记录，用户就再也建
// 不出新目标。
func TestCreateGoalReplacesFinishedGoal(t *testing.T) {
	sessions := &fakeSessionRepository{sessions: map[string]domain.Session{}}
	messages := &fakeMessageRepository{}
	goals := &fakeGoalRepository{goals: map[string]domain.Goal{
		"session-goal": {
			SessionID:    "session-goal",
			Objective:    "旧目标",
			Status:       domain.GoalCompleted,
			MaxTurns:     10,
			TurnsStarted: 3,
			Revision:     1,
			CreatedAt:    time.Now(),
			UpdatedAt:    time.Now(),
		},
	}}
	manager := NewManagerWithRepositories(sessions, messages, nil, nil, goals, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-goal", domain.AgentTypeMain)

	goal, err := manager.CreateGoal(context.Background(), "session-goal", "新目标")
	if err != nil {
		t.Fatalf("CreateGoal() error = %v", err)
	}
	if goal.Objective != "新目标" {
		t.Fatalf("Objective = %q, want the new objective", goal.Objective)
	}
	if goal.Status != domain.GoalActive {
		t.Fatalf("Status = %q, want active", goal.Status)
	}
	if goal.TurnsStarted != 0 {
		t.Fatalf("TurnsStarted = %d, want 0 for a fresh goal", goal.TurnsStarted)
	}
	if clearErr := manager.ClearGoal(context.Background(), "session-goal"); clearErr != nil {
		t.Fatalf("ClearGoal() error = %v", clearErr)
	}
}

// TestCreateGoalRejectsSecondGoal 验证一个会话只能有一个目标。
func TestCreateGoalRejectsSecondGoal(t *testing.T) {
	sessions := &fakeSessionRepository{sessions: map[string]domain.Session{}}
	messages := &fakeMessageRepository{}
	goals := &fakeGoalRepository{goals: map[string]domain.Goal{}}
	manager := NewManagerWithRepositories(sessions, messages, nil, nil, goals, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, fakeLLM{}),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "session-goal", domain.AgentTypeMain)

	if _, err := manager.CreateGoal(context.Background(), "session-goal", "第一个目标"); err != nil {
		t.Fatalf("first CreateGoal() error = %v", err)
	}
	_, err := manager.CreateGoal(context.Background(), "session-goal", "第二个目标")
	if err == nil || !strings.Contains(err.Error(), "already active") {
		t.Fatalf("second CreateGoal() error = %v, want an already-active refusal", err)
	}
	if clearErr := manager.ClearGoal(context.Background(), "session-goal"); clearErr != nil {
		t.Fatalf("ClearGoal() error = %v", clearErr)
	}
}
