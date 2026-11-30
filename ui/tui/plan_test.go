package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// planEventCall 构造一次 update_plan 工具调用。
func planEventCall(t *testing.T, callID string, update domain.PlanUpdate) domain.ToolCallPart {
	t.Helper()
	arguments, err := json.Marshal(update)
	if err != nil {
		t.Fatalf("json.Marshal(plan) error = %v", err)
	}
	return domain.ToolCallPart{
		CallID:    callID,
		Name:      domain.PlanToolName,
		Arguments: arguments,
	}
}

// completePlanEvent 发送一次成功的计划工具完成事件。
func completePlanEvent(
	current *model,
	turnID string,
	call domain.ToolCallPart,
) {
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type:     domain.EventToolStarted,
			ToolCall: &call,
		},
	))
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type:     domain.EventToolCompleted,
			ToolCall: &call,
			ToolResult: &domain.ToolResult{
				Content: "Plan updated",
			},
		},
	))
}

// TestUpdatePlanRendersStructuredPlan 验证普通工具块被替换为结构化计划块。
func TestUpdatePlanRendersStructuredPlan(t *testing.T) {
	current := testModel(t)
	turnID := "turn-plan"
	call := planEventCall(t, "plan-1", domain.PlanUpdate{
		Explanation: "准备实现",
		Plan: []domain.PlanStep{
			{Step: "检查代码", Status: domain.PlanStatusCompleted},
			{Step: "运行测试", Status: domain.PlanStatusInProgress},
			{Step: "整理总结", Status: domain.PlanStatusPending},
		},
	})
	completePlanEvent(current, turnID, call)

	transcript := plainTranscript(current)
	for _, expected := range []string{
		textPlanTitle,
		"1/3 完成",
		textPlanExplanation + "准备实现",
		"检查代码",
		"运行测试",
		"整理总结",
		"✓",
		"◐",
		"○",
	} {
		if !strings.Contains(transcript, expected) {
			t.Fatalf("transcript does not contain %q:\n%s", expected, transcript)
		}
	}
	if strings.Contains(transcript, domain.PlanToolName) {
		t.Fatalf("transcript contains generic tool block for %s", domain.PlanToolName)
	}
}

// TestUpdatePlanUpdatesSameBlock 验证多次计划更新原地替换同一块。
func TestUpdatePlanUpdatesSameBlock(t *testing.T) {
	current := testModel(t)
	turnID := "turn-plan-update"
	first := planEventCall(t, "plan-1", domain.PlanUpdate{
		Plan: []domain.PlanStep{
			{Step: "检查代码", Status: domain.PlanStatusInProgress},
			{Step: "运行测试", Status: domain.PlanStatusPending},
			{Step: "整理总结", Status: domain.PlanStatusPending},
		},
	})
	completePlanEvent(current, turnID, first)
	second := planEventCall(t, "plan-2", domain.PlanUpdate{
		Plan: []domain.PlanStep{
			{Step: "检查代码", Status: domain.PlanStatusCompleted},
			{Step: "运行测试", Status: domain.PlanStatusCompleted},
			{Step: "整理总结", Status: domain.PlanStatusInProgress},
		},
	})
	completePlanEvent(current, turnID, second)

	transcript := plainTranscript(current)
	if !strings.Contains(transcript, "2/3 完成") {
		t.Fatalf("transcript does not contain latest progress:\n%s", transcript)
	}
	if strings.Contains(transcript, "1/3 完成") {
		t.Fatalf("transcript still contains stale progress:\n%s", transcript)
	}
	if strings.Count(transcript, textPlanTitle) != 1 {
		t.Fatalf(
			"plan title count = %d, want 1:\n%s",
			strings.Count(transcript, textPlanTitle),
			transcript,
		)
	}

	planBlocks := 0
	for _, block := range current.blocks {
		if block.kind == blockPlan {
			planBlocks++
		}
	}
	if planBlocks != 1 {
		t.Fatalf("plan block count = %d, want 1", planBlocks)
	}
}

// TestUpdatePlanErrorKeepsPreviousPlan 验证失败的更新不会覆盖上一次有效计划。
func TestUpdatePlanErrorKeepsPreviousPlan(t *testing.T) {
	current := testModel(t)
	turnID := "turn-plan-error"
	valid := planEventCall(t, "plan-valid", domain.PlanUpdate{
		Plan: []domain.PlanStep{
			{Step: "检查代码", Status: domain.PlanStatusCompleted},
			{Step: "运行测试", Status: domain.PlanStatusInProgress},
		},
	})
	completePlanEvent(current, turnID, valid)

	failed := domain.ToolCallPart{
		CallID:    "plan-failed",
		Name:      domain.PlanToolName,
		Arguments: json.RawMessage(`{"plan":[]}`),
	}
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type:     domain.EventToolCompleted,
			ToolCall: &failed,
			ToolResult: &domain.ToolResult{
				Content: "plan must contain at least one step",
				IsError: true,
			},
		},
	))

	transcript := plainTranscript(current)
	if !strings.Contains(transcript, "1/2 完成") {
		t.Fatalf("previous plan was lost:\n%s", transcript)
	}
	if !strings.Contains(transcript, textPlanUpdateFailed) {
		t.Fatalf("plan error was not shown:\n%s", transcript)
	}
}
