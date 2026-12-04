//go:build unix

package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
)

// TestBashToolKillsProcessGroupOnTimeout 验证超时后命令派生的子进程不会继续运行。
//
// 只杀直接子进程时，`go test` 这类后台子树会变成孤儿继续读写工作区，
// 因此用 sleep 模拟后代进程并断言它确实被清理。
func TestBashToolKillsProcessGroupOnTimeout(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tool := &bashTool{baseTool: baseTool{root: root}, timeout: 300 * time.Millisecond}
	arguments, err := json.Marshal(bashInput{Command: "sleep 60 & echo $! > child.pid; wait"})
	if err != nil {
		t.Fatalf("marshal arguments error = %v", err)
	}

	result := tool.Execute(context.Background(), domain.ToolExecutionContext{}, arguments)
	if !result.IsError {
		t.Fatalf("IsError = false, content = %q", result.Content)
	}
	if !strings.Contains(result.Content, "command timed out") {
		t.Fatalf("content = %q, want timeout message", result.Content)
	}

	data, readErr := os.ReadFile(filepath.Join(root, "child.pid"))
	if readErr != nil {
		t.Fatalf("read child pid error = %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
	if convErr != nil {
		t.Fatalf("parse child pid %q error = %v", data, convErr)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		if signalErr := syscall.Kill(pid, 0); signalErr != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("子进程 %d 在超时后仍然存活", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
