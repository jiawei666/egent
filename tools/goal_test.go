package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// fakeGoalRepository 是内存版 goal 仓储，供工具测试使用。
type fakeGoalRepository struct {
	// goals 按会话保存目标。
	goals map[string]domain.Goal
}

// Get 读取会话目标。
func (r *fakeGoalRepository) Get(_ context.Context, sessionID string) (*domain.Goal, error) {
	goal, ok := r.goals[sessionID]
	if !ok {
		return nil, nil
	}
	return &goal, nil
}

// Create 保存新目标。
func (r *fakeGoalRepository) Create(_ context.Context, goal domain.Goal) error {
	if _, ok := r.goals[goal.SessionID]; ok {
		return apperrors.ErrStorageGoalExists
	}
	goal.Revision = 1
	r.goals[goal.SessionID] = goal
	return nil
}

// Update 以版本为条件替换目标。
func (r *fakeGoalRepository) Update(_ context.Context, goal domain.Goal) (domain.Goal, error) {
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
	delete(r.goals, sessionID)
	return nil
}

// BeginTurn 递增轮次。
func (r *fakeGoalRepository) BeginTurn(
	_ context.Context,
	sessionID string,
	_ time.Time,
) (domain.Goal, error) {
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

// newGoalTestRegistry 创建带内存仓储的工具集。
func newGoalTestRegistry(t *testing.T) *domain.ToolRegistry {
	t.Helper()
	goalTools, err := NewGoalTools(&fakeGoalRepository{
		goals: make(map[string]domain.Goal),
	})
	if err != nil {
		t.Fatalf("NewGoalTools() error = %v", err)
	}
	registry, err := domain.NewToolRegistry(goalTools...)
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	return registry
}

// executeGoalTool 执行一个 goal 工具并解码结果。
func executeGoalTool(
	t *testing.T,
	registry *domain.ToolRegistry,
	name string,
	arguments string,
) (domain.ToolResult, map[string]any) {
	t.Helper()
	result := registry.Execute(
		context.Background(),
		domain.ToolExecutionContext{
			SessionID:   "session-1",
			AgentType:   domain.AgentTypeMain,
			DirectHuman: true,
		},
		name,
		json.RawMessage(arguments),
	)
	var decoded map[string]any
	if !result.IsError {
		if err := json.Unmarshal([]byte(result.Content), &decoded); err != nil {
			t.Fatalf("%s result %q is not JSON: %v", name, result.Content, err)
		}
	}
	return result, decoded
}

// TestCreateGoalThenGet 验证创建后可以读回 active 目标。
func TestCreateGoalThenGet(t *testing.T) {
	registry := newGoalTestRegistry(t)

	created, decoded := executeGoalTool(
		t,
		registry,
		"create_goal",
		`{"objective":"补齐测试并跑通 CI"}`,
	)
	if created.IsError {
		t.Fatalf("create_goal = %q", created.Content)
	}
	goal, ok := decoded["goal"].(map[string]any)
	if !ok {
		t.Fatalf("create_goal result = %v, want goal object", decoded)
	}
	if goal["status"] != "active" || goal["objective"] != "补齐测试并跑通 CI" {
		t.Fatalf("create_goal goal = %v", goal)
	}
	if goal["max_turns"] != float64(defaultGoalMaxTurns) {
		t.Fatalf("max_turns = %v, want %d", goal["max_turns"], defaultGoalMaxTurns)
	}

	got, decoded := executeGoalTool(t, registry, "get_goal", `{}`)
	if got.IsError {
		t.Fatalf("get_goal = %q", got.Content)
	}
	if decoded["goal"] == nil {
		t.Fatalf("get_goal = %v, want goal", decoded)
	}
}

// TestCreateGoalRejectsDuplicate 验证同一会话不能建第二个 goal。
func TestCreateGoalRejectsDuplicate(t *testing.T) {
	registry := newGoalTestRegistry(t)
	executeGoalTool(t, registry, "create_goal", `{"objective":"first"}`)

	second, _ := executeGoalTool(t, registry, "create_goal", `{"objective":"second"}`)
	if !second.IsError {
		t.Fatalf("second create_goal = %q, want error", second.Content)
	}
	if !strings.Contains(second.Content, "already exists") {
		t.Fatalf("second create_goal = %q, want already-exists guidance", second.Content)
	}
}

// TestUpdateGoalCompletes 验证 complete 把目标置为 completed。
func TestUpdateGoalCompletes(t *testing.T) {
	registry := newGoalTestRegistry(t)
	executeGoalTool(t, registry, "create_goal", `{"objective":"work"}`)

	result, decoded := executeGoalTool(t, registry, "update_goal", `{"action":"complete"}`)
	if result.IsError {
		t.Fatalf("update_goal(complete) = %q", result.Content)
	}
	goal := decoded["goal"].(map[string]any)
	if goal["status"] != "completed" {
		t.Fatalf("status = %v, want completed", goal["status"])
	}

	again, _ := executeGoalTool(t, registry, "update_goal", `{"action":"complete"}`)
	if !again.IsError {
		t.Fatalf("second complete = %q, want error", again.Content)
	}
}

// TestUpdateGoalBlockedRequiresReason 验证 blocked 必须带具体原因。
func TestUpdateGoalBlockedRequiresReason(t *testing.T) {
	registry := newGoalTestRegistry(t)
	executeGoalTool(t, registry, "create_goal", `{"objective":"work"}`)

	result, _ := executeGoalTool(t, registry, "update_goal", `{"action":"blocked"}`)
	if !result.IsError || !strings.Contains(result.Content, "blocked_reason") {
		t.Fatalf("update_goal(blocked) = %q, want reason requirement", result.Content)
	}

	result, decoded := executeGoalTool(
		t,
		registry,
		"update_goal",
		`{"action":"blocked","blocked_reason":"缺少 CI 凭据"}`,
	)
	if result.IsError {
		t.Fatalf("update_goal(blocked) = %q", result.Content)
	}
	goal := decoded["goal"].(map[string]any)
	if goal["status"] != "blocked" || goal["blocked_reason"] != "缺少 CI 凭据" {
		t.Fatalf("blocked goal = %v", goal)
	}
}

// TestUpdateGoalEditsObjective 验证 edit 只改目标，其余状态保持不变。
func TestUpdateGoalEditsObjective(t *testing.T) {
	registry := newGoalTestRegistry(t)
	executeGoalTool(t, registry, "create_goal", `{"objective":"old"}`)

	result, decoded := executeGoalTool(
		t,
		registry,
		"update_goal",
		`{"action":"edit","objective":"new"}`,
	)
	if result.IsError {
		t.Fatalf("update_goal(edit) = %q", result.Content)
	}
	goal := decoded["goal"].(map[string]any)
	if goal["objective"] != "new" {
		t.Fatalf("edited goal = %v", goal)
	}
	if goal["max_turns"] != float64(defaultGoalMaxTurns) {
		t.Fatalf("max_turns = %v, want %d unchanged", goal["max_turns"], defaultGoalMaxTurns)
	}
	if goal["status"] != "active" {
		t.Fatalf("status = %v, want active", goal["status"])
	}
}

// TestGoalToolsCarryNoPlan 验证目标工具不再接受计划：清单由 todo_write 负责。
func TestGoalToolsCarryNoPlan(t *testing.T) {
	registry := newGoalTestRegistry(t)
	for _, definition := range registry.Definitions() {
		if strings.Contains(string(definition.InputSchema), `"steps"`) {
			t.Fatalf("%s schema still carries steps: %s", definition.Name, definition.InputSchema)
		}
	}

	// 旧参数不再有语义：steps 会被忽略，目标照样建得起来。
	result, decoded := executeGoalTool(
		t,
		registry,
		"create_goal",
		`{"objective":"work","steps":[{"text":"a"}]}`,
	)
	if result.IsError {
		t.Fatalf("create_goal with a stale steps argument = %q", result.Content)
	}
	goal := decoded["goal"].(map[string]any)
	if _, ok := goal["steps"]; ok {
		t.Fatalf("goal snapshot still carries steps: %v", goal)
	}
}

// TestGoalToolsRejectSubagent 验证子 Agent 不能读写 goal。
func TestGoalToolsRejectSubagent(t *testing.T) {
	registry := newGoalTestRegistry(t)
	result := registry.Execute(
		context.Background(),
		domain.ToolExecutionContext{
			SessionID: "session-1",
			AgentType: domain.AgentTypeSub,
		},
		"get_goal",
		json.RawMessage(`{}`),
	)
	if !result.IsError || !strings.Contains(result.Content, "main agent") {
		t.Fatalf("get_goal(subagent) = %q, want main-agent rejection", result.Content)
	}
}

// TestUpdateGoalWithoutGoal 验证没有目标时 update 给出创建提示。
func TestUpdateGoalWithoutGoal(t *testing.T) {
	registry := newGoalTestRegistry(t)
	result, _ := executeGoalTool(t, registry, "update_goal", `{"action":"complete"}`)
	if !result.IsError || !strings.Contains(result.Content, "use create_goal") {
		t.Fatalf("update_goal(no goal) = %q, want creation guidance", result.Content)
	}
}

// executeGoalToolWith 用指定执行上下文调用 goal 工具。
func executeGoalToolWith(
	t *testing.T,
	registry *domain.ToolRegistry,
	name string,
	arguments string,
	execution domain.ToolExecutionContext,
) domain.ToolResult {
	t.Helper()
	return registry.Execute(
		context.Background(),
		execution,
		name,
		json.RawMessage(arguments),
	)
}

// TestGoalCreationRequiresDirectHuman 验证没有人类发起的轮次不能创建目标。
func TestGoalCreationRequiresDirectHuman(t *testing.T) {
	registry := newGoalTestRegistry(t)
	automatic := domain.ToolExecutionContext{
		SessionID: "session-1",
		AgentType: domain.AgentTypeMain,
		GoalTurn:  1,
	}
	result := executeGoalToolWith(
		t,
		registry,
		"create_goal",
		`{"objective":"work"}`,
		automatic,
	)
	if !result.IsError || !strings.Contains(result.Content, "direct human") {
		t.Fatalf("create_goal(automatic) = %q, want direct-human rejection", result.Content)
	}
}

// TestGoalEditsRequireDirectHuman 验证自动轮次不能改目标。
func TestGoalEditsRequireDirectHuman(t *testing.T) {
	registry := newGoalTestRegistry(t)
	executeGoalTool(t, registry, "create_goal", `{"objective":"work"}`)
	automatic := domain.ToolExecutionContext{
		SessionID: "session-1",
		AgentType: domain.AgentTypeMain,
		GoalTurn:  1,
	}
	result := executeGoalToolWith(
		t,
		registry,
		"update_goal",
		`{"action":"edit","objective":"new"}`,
		automatic,
	)
	if !result.IsError || !strings.Contains(result.Content, "direct human") {
		t.Fatalf("update_goal(edit) = %q, want direct-human rejection", result.Content)
	}
}

// TestGoalCompletionAllowedDuringGoalTurn 验证自动续行轮次可以完成或阻塞目标。
func TestGoalCompletionAllowedDuringGoalTurn(t *testing.T) {
	registry := newGoalTestRegistry(t)
	executeGoalTool(t, registry, "create_goal", `{"objective":"work"}`)
	automatic := domain.ToolExecutionContext{
		SessionID: "session-1",
		AgentType: domain.AgentTypeMain,
		GoalTurn:  1,
	}
	result := executeGoalToolWith(t, registry, "update_goal", `{"action":"complete"}`, automatic)
	if result.IsError {
		t.Fatalf("update_goal(complete) during goal turn = %q", result.Content)
	}
}

// TestGoalCompletionRejectedWithoutAuthority 验证既没有人类也没有续行轮次时不能完成。
func TestGoalCompletionRejectedWithoutAuthority(t *testing.T) {
	registry := newGoalTestRegistry(t)
	executeGoalTool(t, registry, "create_goal", `{"objective":"work"}`)
	result := executeGoalToolWith(
		t,
		registry,
		"update_goal",
		`{"action":"complete"}`,
		domain.ToolExecutionContext{
			SessionID: "session-1",
			AgentType: domain.AgentTypeMain,
		},
	)
	if !result.IsError || !strings.Contains(result.Content, "direct human turn") {
		t.Fatalf("update_goal(complete) = %q, want authority rejection", result.Content)
	}
}

// TestGoalDefaultsToSixtyFourTurns 验证轮次上限由宿主固定，不由模型指定。
func TestGoalDefaultsToSixtyFourTurns(t *testing.T) {
	registry := newGoalTestRegistry(t)
	_, decoded := executeGoalTool(t, registry, "create_goal", `{"objective":"work"}`)
	goal := decoded["goal"].(map[string]any)
	if goal["max_turns"] != float64(64) {
		t.Fatalf("max_turns = %v, want 64", goal["max_turns"])
	}
}
