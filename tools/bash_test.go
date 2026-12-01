package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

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

// TestBashToolHonorsParentDeadline 验证宿主 context 超时时不会误报为 0 秒。
func TestBashToolHonorsParentDeadline(t *testing.T) {
	t.Parallel()

	tool := &bashTool{baseTool: baseTool{root: t.TempDir()}}
	arguments, err := json.Marshal(bashInput{Command: "sleep 1"})
	if err != nil {
		t.Fatalf("marshal arguments error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	result := tool.Execute(
		ctx,
		domain.ToolExecutionContext{},
		arguments,
	)
	if !result.IsError {
		t.Fatalf("IsError = false, content = %q", result.Content)
	}
	if !strings.Contains(result.Content, "command timed out") {
		t.Fatalf("content = %q, want timeout message", result.Content)
	}
	if strings.Contains(result.Content, "after 0 seconds") {
		t.Fatalf("content = %q, want no zero-second timeout", result.Content)
	}
}

// TestBashToolResolveTimeout 验证 bash 默认 3 分钟且参数不能超过 1 小时。
func TestBashToolResolveTimeout(t *testing.T) {
	t.Parallel()

	tool := &bashTool{timeout: maxBashToolTimeout}
	cases := map[int]time.Duration{
		0:    defaultBashTimeout,
		30:   30 * time.Second,
		600:  10 * time.Minute,
		900:  15 * time.Minute,
		3600: maxBashToolTimeout,
		7200: maxBashToolTimeout,
	}
	for seconds, want := range cases {
		if got := tool.resolveTimeout(seconds); got != want {
			t.Fatalf(
				"resolveTimeout(%d) = %s, want %s",
				seconds,
				got,
				want,
			)
		}
	}
}
