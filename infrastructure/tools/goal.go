package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/application/tool"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// defaultGoalMaxTurns 是目标允许的续行轮数，与 Runtime 共用同一个默认值。
const defaultGoalMaxTurns = agentsession.DefaultGoalMaxTurns

// goalUseCases 是目标工具依赖的应用能力：读目标、按调用资格变更。
//
// 工具只解析参数与渲染结果：权限判定、领域状态转换和落库都在应用用例里完成，
// 不在这里另写一套目标规则。
type goalUseCases interface {
	// Goal 读取会话目标。
	Goal(context.Context, string) (*agentsession.Goal, error)
	// CreateGoalFromTool 以工具身份创建目标。
	CreateGoalFromTool(context.Context, agentsession.GoalToolRequest, string) (*agentsession.Goal, error)
	// EditGoalObjectiveFromTool 以工具身份替换完成标准。
	EditGoalObjectiveFromTool(context.Context, agentsession.GoalToolRequest, string) (*agentsession.Goal, error)
	// CompleteGoalFromTool 以工具身份完成目标。
	CompleteGoalFromTool(context.Context, agentsession.GoalToolRequest) (*agentsession.Goal, error)
	// BlockGoalFromTool 以工具身份阻塞目标。
	BlockGoalFromTool(context.Context, agentsession.GoalToolRequest, string) (*agentsession.Goal, error)
}

// goalTools 是三个 goal 工具共享的应用依赖。
type goalTools struct {
	// useCases 提供目标用例。
	useCases goalUseCases
}

// NewGoalTools 创建 get_goal、create_goal 和 update_goal 三个工具。
func NewGoalTools(useCases goalUseCases) ([]tool.Tool, error) {
	if useCases == nil {
		return nil, fmt.Errorf("tools: goal use cases are required")
	}
	goals := &goalTools{useCases: useCases}
	return []tool.Tool{
		&getGoalTool{goals: goals},
		&createGoalTool{goals: goals},
		&updateGoalTool{goals: goals},
	}, nil
}

// goalValue 是三个工具共用的模型可见结果。
type goalValue struct {
	// Goal 是当前目标；没有目标时为 nil。
	Goal *goalSnapshot `json:"goal"`
}

// goalSnapshot 是模型可见的目标快照。
type goalSnapshot struct {
	// Objective 是完成标准。
	Objective string `json:"objective"`
	// Status 是生命周期状态。
	Status string `json:"status"`
	// TurnsStarted 是已经开始的续行轮数。
	TurnsStarted int `json:"turns_started"`
	// MaxTurns 是允许的最大续行轮数。
	MaxTurns int `json:"max_turns"`
	// BlockedReason 是阻塞原因，仅在 blocked 时出现。
	BlockedReason string `json:"blocked_reason,omitempty"`
}

// snapshot 把领域对象转换为模型可见快照。
func snapshot(goal *agentsession.Goal) *goalSnapshot {
	if goal == nil {
		return nil
	}
	return &goalSnapshot{
		Objective:     goal.Objective,
		Status:        string(goal.Status),
		TurnsStarted:  goal.TurnsStarted,
		MaxTurns:      goal.MaxTurns,
		BlockedReason: goal.BlockedReason,
	}
}

// render 把结果编码为紧凑 JSON。
func (v goalValue) render() string {
	encoded, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf(`{"goal":null,"error":%q}`, err.Error())
	}
	return string(encoded)
}

// load 读取会话的 goal。
func (t *goalTools) load(
	ctx context.Context,
	execution tool.ToolExecutionContext,
) (*agentsession.Goal, error) {
	if execution.SessionID == "" {
		return nil, fmt.Errorf("goal tools require a session")
	}
	if execution.IsSubagent {
		return nil, fmt.Errorf("goal tools are available to the main agent only")
	}
	return t.useCases.Goal(ctx, execution.SessionID)
}

// request 把执行上下文里的调用方事实交给应用用例。
func request(execution tool.ToolExecutionContext) agentsession.GoalToolRequest {
	return agentsession.GoalToolRequest{
		SessionID:   execution.SessionID,
		DirectHuman: execution.DirectHuman,
		GoalTurn:    execution.GoalTurn,
	}
}

// failure 把仓储错误转换为模型可读的失败结果。
func failure(err error) agenttool.ToolResult {
	content := err.Error()
	switch {
	case errors.Is(err, apperrors.ErrRuntimeGoalForbidden):
		content = "goal changes require a direct human request in this turn; " +
			"only complete and blocked are accepted during an automatic goal turn"
	case errors.Is(err, apperrors.ErrStorageGoalExists):
		content = "a goal already exists for this session; use update_goal to change it"
	case errors.Is(err, apperrors.ErrStorageGoalStale):
		content = "the goal changed while this call was running; read it again with get_goal"
	case errors.Is(err, apperrors.ErrStorageGoalTurnLimit):
		content = "the goal reached its turn limit; clear it with /goal clear to start a new one"
	case errors.Is(err, apperrors.ErrStorageNotFound):
		content = "no goal is set for this session"
	}
	return agenttool.ToolResult{Content: content, IsError: true}
}

// getGoalTool 读取当前目标。
type getGoalTool struct {
	// goals 是共享的仓储依赖。
	goals *goalTools
}

// Definition 返回 get_goal 的工具描述。
func (t *getGoalTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name:        "get_goal",
		Description: "Read the current session's persisted goal. Returns null when no goal is set.",
		InputSchema: objectSchema(map[string]any{}),
	}
}

// IsConcurrencySafe 报告只读调用可以并发。
func (t *getGoalTool) IsConcurrencySafe(json.RawMessage) bool {
	return true
}

// Execute 读取并返回当前目标。
func (t *getGoalTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	_ json.RawMessage,
) agenttool.ToolResult {
	goal, err := t.goals.load(ctx, execution)
	if err != nil {
		return failure(err)
	}
	return agenttool.ToolResult{Content: goalValue{Goal: snapshot(goal)}.render()}
}

// createGoalTool 创建持久目标。
type createGoalTool struct {
	// goals 是共享的仓储依赖。
	goals *goalTools
}

// Definition 返回 create_goal 的工具描述。
func (t *createGoalTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name: "create_goal",
		Description: "Create the session's persisted goal from a completion objective. An active " +
			"goal keeps the session working across automatic continuation turns.",
		InputSchema: objectSchema(map[string]any{
			"objective": stringProperty(
				"The concrete completion objective inferred from the direct human request.",
			),
		}, "objective"),
	}
}

// IsConcurrencySafe 报告写操作必须独占。
func (t *createGoalTool) IsConcurrencySafe(json.RawMessage) bool {
	return false
}

// Execute 创建目标并返回新状态。
func (t *createGoalTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	var input struct {
		// Objective 是完成标准。
		Objective string `json:"objective"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return agenttool.ToolResult{
			Content: fmt.Sprintf("create_goal arguments are invalid: %v", err),
			IsError: true,
		}
	}
	objective := strings.TrimSpace(input.Objective)
	if objective == "" {
		return agenttool.ToolResult{
			Content: "create_goal requires a non-empty objective",
			IsError: true,
		}
	}
	if _, err := t.goals.load(ctx, execution); err != nil {
		return failure(err)
	}
	goal, err := t.goals.useCases.CreateGoalFromTool(ctx, request(execution), objective)
	if err != nil {
		return failure(err)
	}
	return agenttool.ToolResult{Content: goalValue{Goal: snapshot(goal)}.render()}
}

// updateGoalTool 变更当前目标。
type updateGoalTool struct {
	// goals 是共享的仓储依赖。
	goals *goalTools
}

// Definition 返回 update_goal 的工具描述。
func (t *updateGoalTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name: "update_goal",
		Description: "Update the current goal. edit replaces the completion standard, complete " +
			"ends the goal, blocked records a concrete condition that prevents progress.",
		InputSchema: objectSchema(map[string]any{
			"action": map[string]any{
				"type":        "string",
				"description": "edit replaces the objective; complete ends the goal; blocked records a blocker.",
				"enum":        []string{"edit", "complete", "blocked"},
			},
			"objective": stringProperty(
				"Replacement completion standard; valid only with action edit.",
			),
			"blocked_reason": stringProperty(
				"Required with action blocked: the concrete condition that persisted across turns.",
			),
		}, "action"),
	}
}

// IsConcurrencySafe 报告写操作必须独占。
func (t *updateGoalTool) IsConcurrencySafe(json.RawMessage) bool {
	return false
}

// Execute 按动作变更目标并返回新状态。
func (t *updateGoalTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	var input struct {
		// Action 是变更动作。
		Action string `json:"action"`
		// Objective 是可选的新完成标准。
		Objective string `json:"objective"`
		// BlockedReason 是阻塞原因。
		BlockedReason string `json:"blocked_reason"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return agenttool.ToolResult{
			Content: fmt.Sprintf("update_goal arguments are invalid: %v", err),
			IsError: true,
		}
	}
	goal, err := t.goals.load(ctx, execution)
	if err != nil {
		return failure(err)
	}
	if goal == nil {
		return agenttool.ToolResult{
			Content: "no goal is set for this session; use create_goal first",
			IsError: true,
		}
	}

	switch input.Action {
	case "edit":
		objective := strings.TrimSpace(input.Objective)
		if objective == "" {
			return agenttool.ToolResult{
				Content: "action edit requires a non-empty objective",
				IsError: true,
			}
		}
		updated, err := t.goals.useCases.EditGoalObjectiveFromTool(ctx, request(execution), objective)
		if err != nil {
			return failure(err)
		}
		return agenttool.ToolResult{Content: goalValue{Goal: snapshot(updated)}.render()}
	case "complete":
		updated, err := t.goals.useCases.CompleteGoalFromTool(ctx, request(execution))
		if err != nil {
			return failure(err)
		}
		return agenttool.ToolResult{Content: goalValue{Goal: snapshot(updated)}.render()}
	case "blocked":
		updated, err := t.goals.useCases.BlockGoalFromTool(ctx, request(execution), input.BlockedReason)
		if err != nil {
			return failure(err)
		}
		return agenttool.ToolResult{Content: goalValue{Goal: snapshot(updated)}.render()}
	}
	return agenttool.ToolResult{
		Content: fmt.Sprintf("unknown update_goal action %q", input.Action),
		IsError: true,
	}
}
