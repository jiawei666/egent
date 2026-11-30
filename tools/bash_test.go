package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestBashToolReportsMissingBash 验证 PATH 中没有 bash 时返回可读错误。
func TestBashToolReportsMissingBash(t *testing.T) {
	emptyDir := t.TempDir()
	t.Setenv("PATH", emptyDir)

	tool := &bashTool{baseTool: baseTool{root: emptyDir}}
	arguments, err := json.Marshal(bashInput{Command: "echo hi"})
	if err != nil {
		t.Fatalf("marshal arguments error = %v", err)
	}

	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		arguments,
	)
	if !result.IsError {
		t.Fatalf("IsError = false, content = %q", result.Content)
	}
	if !strings.Contains(result.Content, "bash was not found") {
		t.Fatalf("content = %q, want missing bash hint", result.Content)
	}
}
