package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestEditToolReportsFileChange 验证编辑工具返回结构化统一 diff。
func TestEditToolReportsFileChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	filename := filepath.Join(root, "example.txt")
	if err := os.WriteFile(filename, []byte("old value\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	tool := &editTool{baseTool: baseTool{root: root}}
	arguments := json.RawMessage(`{
		"path": "example.txt",
		"edits": [{"oldText": "old value", "newText": "new value"}]
	}`)
	result := tool.Execute(context.Background(), domain.ToolExecutionContext{}, arguments)
	if result.IsError {
		t.Fatalf("Execute() returned error: %s", result.Content)
	}
	if len(result.FileChanges) != 1 {
		t.Fatalf("FileChanges length = %d, want 1", len(result.FileChanges))
	}

	change := result.FileChanges[0]
	if change.Path != "example.txt" {
		t.Errorf("Path = %q, want example.txt", change.Path)
	}
	if change.Kind != domain.FileChangeUpdated {
		t.Errorf("Kind = %q, want %q", change.Kind, domain.FileChangeUpdated)
	}
	if !strings.Contains(change.UnifiedDiff, "-old value") {
		t.Errorf("UnifiedDiff = %q, want removed old value", change.UnifiedDiff)
	}
	if !strings.Contains(change.UnifiedDiff, "+new value") {
		t.Errorf("UnifiedDiff = %q, want added new value", change.UnifiedDiff)
	}
	if change.AddedLines != 1 || change.RemovedLines != 1 {
		t.Errorf(
			"line counts = +%d -%d, want +1 -1",
			change.AddedLines,
			change.RemovedLines,
		)
	}
}

// TestWriteToolReportsFileChanges 验证新建和覆盖文件返回正确的改动种类。
func TestWriteToolReportsFileChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tool := &writeTool{baseTool: baseTool{root: root}}

	created := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"created.txt","content":"first\n"}`),
	)
	if created.IsError {
		t.Fatalf("create Execute() returned error: %s", created.Content)
	}
	if len(created.FileChanges) != 1 {
		t.Fatalf("create FileChanges length = %d, want 1", len(created.FileChanges))
	}
	if created.FileChanges[0].Kind != domain.FileChangeAdded {
		t.Errorf(
			"create Kind = %q, want %q",
			created.FileChanges[0].Kind,
			domain.FileChangeAdded,
		)
	}
	if !strings.Contains(created.FileChanges[0].UnifiedDiff, "+first") {
		t.Errorf(
			"create UnifiedDiff = %q, want added first content",
			created.FileChanges[0].UnifiedDiff,
		)
	}
	if created.FileChanges[0].AddedLines != 1 || created.FileChanges[0].RemovedLines != 0 {
		t.Errorf(
			"create line counts = +%d -%d, want +1 -0",
			created.FileChanges[0].AddedLines,
			created.FileChanges[0].RemovedLines,
		)
	}

	updated := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"created.txt","content":"second\n"}`),
	)
	if updated.IsError {
		t.Fatalf("update Execute() returned error: %s", updated.Content)
	}
	if len(updated.FileChanges) != 1 {
		t.Fatalf("update FileChanges length = %d, want 1", len(updated.FileChanges))
	}
	if updated.FileChanges[0].Kind != domain.FileChangeUpdated {
		t.Errorf(
			"update Kind = %q, want %q",
			updated.FileChanges[0].Kind,
			domain.FileChangeUpdated,
		)
	}
	if !strings.Contains(updated.FileChanges[0].UnifiedDiff, "-first") {
		t.Errorf(
			"update UnifiedDiff = %q, want removed first content",
			updated.FileChanges[0].UnifiedDiff,
		)
	}
	if !strings.Contains(updated.FileChanges[0].UnifiedDiff, "+second") {
		t.Errorf(
			"update UnifiedDiff = %q, want added second content",
			updated.FileChanges[0].UnifiedDiff,
		)
	}
	if updated.FileChanges[0].AddedLines != 1 || updated.FileChanges[0].RemovedLines != 1 {
		t.Errorf(
			"update line counts = +%d -%d, want +1 -1",
			updated.FileChanges[0].AddedLines,
			updated.FileChanges[0].RemovedLines,
		)
	}
}
