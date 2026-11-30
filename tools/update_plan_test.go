package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestUpdatePlanToolAcceptsValidPlan 验证有效计划返回简短确认。
func TestUpdatePlanToolAcceptsValidPlan(t *testing.T) {
	tool := &updatePlanTool{}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{
			"explanation":"准备实现",
			"plan":[
				{"step":"检查代码","status":"in_progress"},
				{"step":"运行测试","status":"pending"}
			]
		}`),
	)
	if result.IsError {
		t.Fatalf("Execute() error = %s", result.Content)
	}
	if result.Content != "Plan updated" {
		t.Fatalf("Execute() content = %q, want Plan updated", result.Content)
	}
	if tool.IsConcurrencySafe(nil) {
		t.Fatal("update_plan must be exclusive")
	}
}

// TestUpdatePlanToolRejectsInvalidPlan 验证空步骤、非法状态和多个进行中步骤会被拒绝。
func TestUpdatePlanToolRejectsInvalidPlan(t *testing.T) {
	tool := &updatePlanTool{}
	tests := []struct {
		name      string
		arguments string
		want      string
	}{
		{
			name:      "empty plan",
			arguments: `{}`,
			want:      "at least one step",
		},
		{
			name:      "empty step",
			arguments: `{"plan":[{"step":" ","status":"pending"}]}`,
			want:      "must not be empty",
		},
		{
			name:      "invalid status",
			arguments: `{"plan":[{"step":"检查","status":"unknown"}]}`,
			want:      "invalid",
		},
		{
			name: "multiple in progress",
			arguments: `{"plan":[
				{"step":"一","status":"in_progress"},
				{"step":"二","status":"in_progress"}
			]}`,
			want: "at most one in_progress",
		},
		{
			name:      "invalid json",
			arguments: `{"plan":`,
			want:      "decode plan update",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := tool.Execute(
				context.Background(),
				domain.ToolExecutionContext{},
				json.RawMessage(test.arguments),
			)
			if !result.IsError {
				t.Fatalf("Execute() = %q, want error", result.Content)
			}
			if !strings.Contains(result.Content, test.want) {
				t.Fatalf("Execute() content = %q, want %q", result.Content, test.want)
			}
		})
	}
}
