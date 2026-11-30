package tools

import (
	"context"
	"encoding/json"

	"github.com/jiawei666/egent/domain"
)

// updatePlanTool 更新当前任务的可见计划。
type updatePlanTool struct{}

// Definition 返回 update_plan 工具的描述和参数 schema。
func (t *updatePlanTool) Definition() domain.ToolDefinition {
	stepSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"step": stringProperty("Task step text."),
			"status": map[string]any{
				"type":        "string",
				"description": "Step status.",
				"enum": []string{
					string(domain.PlanStatusPending),
					string(domain.PlanStatusInProgress),
					string(domain.PlanStatusCompleted),
				},
			},
		},
		"required":             []string{"step", "status"},
		"additionalProperties": false,
	}
	return domain.ToolDefinition{
		Name: domain.PlanToolName,
		Description: "Update the current task plan with a complete ordered checklist. " +
			"Use this for non-trivial multi-step tasks, not for simple requests. " +
			"At most one step may be in_progress.",
		InputSchema: objectSchema(map[string]any{
			"explanation": stringProperty("Optional explanation for this plan update."),
			"plan": map[string]any{
				"type":        "array",
				"description": "Ordered plan steps.",
				"minItems":    1,
				"items":       stepSchema,
			},
		}, "plan"),
	}
}

// IsConcurrencySafe 报告计划更新必须独占执行，避免多个更新覆盖顺序。
func (t *updatePlanTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return false
}

// Execute 校验计划参数；结构化展示由 TUI 从工具调用参数中读取。
func (t *updatePlanTool) Execute(
	ctx context.Context,
	_ domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	if err := ctx.Err(); err != nil {
		return errorResult(err)
	}
	if _, err := domain.ParsePlanUpdate(arguments); err != nil {
		return errorResult(err)
	}
	return domain.ToolResult{Content: "Plan updated"}
}
