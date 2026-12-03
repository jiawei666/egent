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

// TestBaseToolPathUsesSessionWorkingDirectory 验证工具按会话目录解析相对路径。
func TestBaseToolPathUsesSessionWorkingDirectory(t *testing.T) {
	base := baseTool{root: "/default/root"}

	got := base.path(
		domain.ToolExecutionContext{WorkingDirectory: "/work/alpha"},
		"notes.txt",
	)
	if got != "/work/alpha/notes.txt" {
		t.Fatalf("path = %q, want /work/alpha/notes.txt", got)
	}

	// 相对路径不是可信的会话目录，回退到注册时的根目录。
	got = base.path(
		domain.ToolExecutionContext{WorkingDirectory: "relative/dir"},
		"notes.txt",
	)
	if got != "/default/root/notes.txt" {
		t.Fatalf("path with relative working dir = %q, want default root", got)
	}

	got = base.path(domain.ToolExecutionContext{}, "notes.txt")
	if got != "/default/root/notes.txt" {
		t.Fatalf("path without working dir = %q, want default root", got)
	}
}

// TestReadToolReadsFromSessionWorkingDirectory 验证 read 在会话目录里取文件。
func TestReadToolReadsFromSessionWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(other, "note.txt"),
		[]byte("from other project\n"),
		0o644,
	); err != nil {
		t.Fatalf("write note: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{WorkingDirectory: other},
		json.RawMessage(`{"path":"note.txt"}`),
	)
	if result.IsError {
		t.Fatalf("read from session dir failed: %s", result.Content)
	}
	if !strings.Contains(result.Content, "from other project") {
		t.Fatalf("read content = %q, want file from session dir", result.Content)
	}
}

// TestBashToolRunsInSessionWorkingDirectory 验证 bash 在会话目录里执行命令。
func TestBashToolRunsInSessionWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()

	tool := &bashTool{baseTool: baseTool{root: root}, timeout: maxBashToolTimeout}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{WorkingDirectory: other},
		json.RawMessage(`{"command":"pwd"}`),
	)
	if result.IsError {
		t.Fatalf("bash in session dir failed: %s", result.Content)
	}
	if !strings.Contains(result.Content, other) {
		t.Fatalf("pwd output = %q, want %q", result.Content, other)
	}
}
