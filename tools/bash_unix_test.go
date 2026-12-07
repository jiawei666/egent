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
//
// 工具同步阻塞到超时，所以先启动轮次再等 pid 文件出现：在慢机器上
// bash 启动本身可能就要几百毫秒，把超时设短会把「shell 还没写出 pid」
// 误判成「后代进程没被杀掉」。
func TestBashToolKillsProcessGroupOnTimeout(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tool := &bashTool{baseTool: baseTool{root: root}, timeout: time.Second}
	arguments, err := json.Marshal(bashInput{Command: "sleep 60 & echo $! > child.pid; wait"})
	if err != nil {
		t.Fatalf("marshal arguments error = %v", err)
	}

	resultCh := make(chan domain.ToolResult, 1)
	go func() {
		resultCh <- tool.Execute(context.Background(), domain.ToolExecutionContext{}, arguments)
	}()

	pid := waitForChildPID(t, filepath.Join(root, "child.pid"), 3*time.Second)

	result := <-resultCh
	if !result.IsError {
		t.Fatalf("IsError = false, content = %q", result.Content)
	}
	if !strings.Contains(result.Content, "command timed out") {
		t.Fatalf("content = %q, want timeout message", result.Content)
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

// waitForChildPID 等待 pid 文件出现并返回其中的进程号。
//
// 文件没出现说明命令根本没执行到写 pid 那一步，是环境问题而不是断言失败，
// 因此直接报出等待时长和最后一次读取错误。
func waitForChildPID(t *testing.T, path string, timeout time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var readErr error
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(data))); convErr == nil {
				return pid
			}
		}
		readErr = err
		if time.Now().After(deadline) {
			t.Fatalf("child pid file %s did not appear within %s: %v", path, timeout, readErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
