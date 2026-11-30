package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PlanToolName 是更新当前任务计划的工具名称。
const PlanToolName = "update_plan"

// PlanStatus 描述计划步骤的执行状态。
type PlanStatus string

const (
	// PlanStatusPending 表示步骤尚未开始。
	PlanStatusPending PlanStatus = "pending"
	// PlanStatusInProgress 表示步骤正在执行。
	PlanStatusInProgress PlanStatus = "in_progress"
	// PlanStatusCompleted 表示步骤已经完成。
	PlanStatusCompleted PlanStatus = "completed"
)

// Valid 报告计划状态是否是受支持的值。
func (status PlanStatus) Valid() bool {
	switch status {
	case PlanStatusPending, PlanStatusInProgress, PlanStatusCompleted:
		return true
	default:
		return false
	}
}

// PlanStep 是计划中的一个可验证步骤。
type PlanStep struct {
	// Step 是步骤说明。
	Step string `json:"step"`
	// Status 是步骤当前状态。
	Status PlanStatus `json:"status"`
}

// PlanUpdate 是 update_plan 工具的一次完整计划更新。
type PlanUpdate struct {
	// Explanation 是本次更新的可选说明。
	Explanation string `json:"explanation,omitempty"`
	// Plan 是按执行顺序排列的计划步骤。
	Plan []PlanStep `json:"plan"`
}

// ParsePlanUpdate 解码并校验 update_plan 参数。
func ParsePlanUpdate(arguments json.RawMessage) (PlanUpdate, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	var update PlanUpdate
	if err := json.Unmarshal(arguments, &update); err != nil {
		return PlanUpdate{}, fmt.Errorf("decode plan update: %w", err)
	}
	if err := update.Validate(); err != nil {
		return PlanUpdate{}, err
	}
	return update, nil
}

// Validate 检查计划是否包含有效步骤，且最多一个步骤处于进行中。
func (update PlanUpdate) Validate() error {
	if len(update.Plan) == 0 {
		return fmt.Errorf("plan must contain at least one step")
	}

	inProgress := 0
	for index, step := range update.Plan {
		if strings.TrimSpace(step.Step) == "" {
			return fmt.Errorf("plan[%d].step must not be empty", index)
		}
		if !step.Status.Valid() {
			return fmt.Errorf("plan[%d].status %q is invalid", index, step.Status)
		}
		if step.Status == PlanStatusInProgress {
			inProgress++
		}
	}
	if inProgress > 1 {
		return fmt.Errorf("plan must contain at most one in_progress step")
	}
	return nil
}

// CompletedSteps 返回计划中已经完成的步骤数。
func (update PlanUpdate) CompletedSteps() int {
	completed := 0
	for _, step := range update.Plan {
		if step.Status == PlanStatusCompleted {
			completed++
		}
	}
	return completed
}
