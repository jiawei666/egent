package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// defaultGoalMaxTurns 是目标允许的续行轮数，与 Runtime 共用同一个默认值。
const defaultGoalMaxTurns = domain.DefaultGoalMaxTurns

// goalTools 是三个 goal 工具共享的仓储依赖。
type goalTools struct {
	// repo 持久化每个会话最多一个 goal。
	repo domain.GoalRepository
}

// NewGoalTools 创建 get_goal、create_goal 和 update_goal 三个工具。
func NewGoalTools(repo domain.GoalRepository) ([]domain.Tool, error) {
	if repo == nil {
		return nil, fmt.Errorf("tools: goal repository is required")
	}
	goals := &goalTools{repo: repo}
	return []domain.Tool{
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
func snapshot(goal *domain.Goal) *goalSnapshot {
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
	execution domain.ToolExecutionContext,
) (*domain.Goal, error) {
	if execution.SessionID == "" {
		return nil, fmt.Errorf("goal tools require a session")
	}
	if execution.AgentType == domain.AgentTypeSub {
		return nil, fmt.Errorf("goal tools are available to the main agent only")
	}
	return t.repo.Get(ctx, execution.SessionID)
}

// requireDirectHuman 要求本轮存在直接人类消息。
//
// 自动续行、子 Agent 和调度器都可以调用工具，但它们不能替人决定"开一个
// 目标"或"改目标"：那类决定要么由人发起，要么由人通过界面完成。
func requireDirectHuman(
	execution domain.ToolExecutionContext,
	action string,
) *domain.ToolResult {
	if execution.DirectHuman {
		return nil
	}
	result := domain.ToolResult{
		Content: "goal " + action + " requires a direct human request in this turn; " +
			"only complete and blocked are accepted during an automatic goal turn",
		IsError: true,
	}
	return &result
}

// failure 把仓储错误转换为模型可读的失败结果。
func failure(err error) domain.ToolResult {
	content := err.Error()
	switch {
	case errors.Is(err, apperrors.ErrStorageGoalExists):
		content = "a goal already exists for this session; use update_goal to change it"
	case errors.Is(err, apperrors.ErrStorageGoalStale):
		content = "the goal changed while this call was running; read it again with get_goal"
	case errors.Is(err, apperrors.ErrStorageGoalTurnLimit):
		content = "the goal reached its turn limit; clear it with /goal clear to start a new one"
	case errors.Is(err, apperrors.ErrStorageNotFound):
		content = "no goal is set for this session"
	}
	return domain.ToolResult{Content: content, IsError: true}
}

// getGoalTool 读取当前目标。
type getGoalTool struct {
	// goals 是共享的仓储依赖。
	goals *goalTools
}

// Definition 返回 get_goal 的工具描述。
func (t *getGoalTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "get_goal",
		Description: "Read the current session goal. Returns null when no goal is set. " +
			"Read it before deciding whether the whole objective is achieved.",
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
	execution domain.ToolExecutionContext,
	_ json.RawMessage,
) domain.ToolResult {
	goal, err := t.goals.load(ctx, execution)
	if err != nil {
		return failure(err)
	}
	return domain.ToolResult{Content: goalValue{Goal: snapshot(goal)}.render()}
}

// createGoalTool 创建持久目标。
type createGoalTool struct {
	// goals 是共享的仓储依赖。
	goals *goalTools
}

// Definition 返回 create_goal 的工具描述。
func (t *createGoalTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "create_goal",
		Description: "Create a persisted goal that keeps this session working across automatic " +
			"continuation turns. Use it when a direct human request is a long-running objective " +
			"that needs several turns of work and verification; do not use it for work that fits " +
			"in a single turn.",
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
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		// Objective 是完成标准。
		Objective string `json:"objective"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{
			Content: fmt.Sprintf("create_goal arguments are invalid: %v", err),
			IsError: true,
		}
	}
	objective := strings.TrimSpace(input.Objective)
	if objective == "" {
		return domain.ToolResult{
			Content: "create_goal requires a non-empty objective",
			IsError: true,
		}
	}
	if rejected := requireDirectHuman(execution, "creation"); rejected != nil {
		return *rejected
	}
	if _, err := t.goals.load(ctx, execution); err != nil {
		return failure(err)
	}
	now := time.Now()
	if err := t.goals.repo.Create(ctx, domain.Goal{
		SessionID: execution.SessionID,
		Objective: objective,
		Status:    domain.GoalActive,
		MaxTurns:  defaultGoalMaxTurns,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return failure(err)
	}
	goal, err := t.goals.repo.Get(ctx, execution.SessionID)
	if err != nil {
		return failure(err)
	}
	return domain.ToolResult{Content: goalValue{Goal: snapshot(goal)}.render()}
}

// updateGoalTool 变更当前目标。
type updateGoalTool struct {
	// goals 是共享的仓储依赖。
	goals *goalTools
}

// Definition 返回 update_goal 的工具描述。
func (t *updateGoalTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "update_goal",
		Description: "Update the current goal. edit replaces the completion standard and " +
			"requires a direct human request; complete ends the goal; blocked records a concrete " +
			"condition that prevents progress. The round's task list is todo_write, not this tool.",
		InputSchema: objectSchema(map[string]any{
			"action": map[string]any{
				"type":        "string",
				"description": "edit replaces the objective; complete ends the goal; blocked records a blocker.",
				"enum":        []string{"edit", "complete", "blocked"},
				"required":    true,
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
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		// Action 是变更动作。
		Action string `json:"action"`
		// Objective 是可选的新完成标准。
		Objective string `json:"objective"`
		// BlockedReason 是阻塞原因。
		BlockedReason string `json:"blocked_reason"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{
			Content: fmt.Sprintf("update_goal arguments are invalid: %v", err),
			IsError: true,
		}
	}
	goal, err := t.goals.load(ctx, execution)
	if err != nil {
		return failure(err)
	}
	if goal == nil {
		return domain.ToolResult{
			Content: "no goal is set for this session; use create_goal first",
			IsError: true,
		}
	}

	switch input.Action {
	case "edit":
		// 改判据是会话级的决定，只有人类发起的轮次能调。
		if rejected := requireDirectHuman(execution, input.Action); rejected != nil {
			return *rejected
		}
	case "complete", "blocked":
		if !execution.DirectHuman && execution.GoalTurn == 0 {
			result := domain.ToolResult{
				Content: "completing or blocking a goal needs a direct human turn " +
					"or the current goal turn",
				IsError: true,
			}
			return result
		}
	}

	next := *goal
	switch input.Action {
	case "edit":
		objective := strings.TrimSpace(input.Objective)
		if objective == "" {
			return domain.ToolResult{
				Content: "action edit requires a non-empty objective",
				IsError: true,
			}
		}
		next.Objective = objective
	case "complete":
		if next.Status == domain.GoalCompleted {
			return domain.ToolResult{
				Content: "the goal is already completed",
				IsError: true,
			}
		}
		next.Status = domain.GoalCompleted
	case "blocked":
		reason := strings.TrimSpace(input.BlockedReason)
		if reason == "" {
			return domain.ToolResult{
				Content: "blocked requires a non-empty blocked_reason",
				IsError: true,
			}
		}
		if next.Status != domain.GoalActive {
			return domain.ToolResult{
				Content: fmt.Sprintf("cannot block a goal in status %s", next.Status),
				IsError: true,
			}
		}
		next.Status = domain.GoalBlocked
		next.BlockedReason = reason
	default:
		return domain.ToolResult{
			Content: fmt.Sprintf("unknown update_goal action %q", input.Action),
			IsError: true,
		}
	}

	updated, err := t.goals.repo.Update(ctx, next)
	if err != nil {
		return failure(err)
	}
	return domain.ToolResult{Content: goalValue{Goal: snapshot(&updated)}.render()}
}
