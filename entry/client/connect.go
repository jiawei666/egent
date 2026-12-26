package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"connectrpc.com/connect"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/proto"
)

// 客户端与共享内核的握手参数。
const (
	// probeTimeout 是探测已有内核的单次等待上限。
	probeTimeout = 800 * time.Millisecond
	// startupTimeout 是等待自动启动的内核就绪的最长时间。
	startupTimeout = 20 * time.Second
	// startupPoll 是启动期间的探测间隔。
	startupPoll = 50 * time.Millisecond
)

// Connect 返回连接到本机共享内核的客户端，没有内核时自动启动一个。
//
// 所有客户端共用同一内核进程：轮次、目标续行和工具执行都在内核里，客户端退出
// 只断开自己的连接，不结束已经接受的轮次。调用方退出前应调用 Disconnect。
//
// 返回只说明内核进程可以用了，不代表工具（含 MCP）已经加载完：内核在后台连接
// 服务器，加载期间 StartTurn 会返回「工具加载中」。交互式客户端要在加载期间就
// 把界面显示出来，所以这里不阻塞；需要工具就绪后再启动轮次的入口（一次性命令）
// 自己按 GetInfo 的 MCPLoading 等待。
func Connect(ctx context.Context, cfg config.Config) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	addr := config.DefaultAddr()
	if host, port, err := net.SplitHostPort(addr); err != nil || port == "" || !config.Loopback(host) {
		return nil, fmt.Errorf("serve: invalid kernel address %q", addr)
	}
	c := New(nil, "http://"+addr)
	if ready, err := probe(ctx, c); ready {
		return c, nil
	} else if err != nil && !unreachable(err) {
		return nil, fmt.Errorf("serve: kernel at %s is not usable: %w", addr, err)
	}
	if err := startKernel(cfg, addr); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(startupTimeout)
	for {
		if ready, err := probe(ctx, c); ready {
			return c, nil
		} else if err != nil && !unreachable(err) {
			return nil, fmt.Errorf("serve: kernel at %s is not usable: %w", addr, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf(
				"serve: kernel at %s did not become ready in %s, see %s",
				addr, startupTimeout, logPath(cfg),
			)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(startupPoll):
		}
	}
}

// probe 报告内核是否已就绪，并校验协议版本一致。
func probe(ctx context.Context, c *Client) (bool, error) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	info, err := c.GetInfo(probeCtx)
	if err != nil {
		return false, err
	}
	if info.ProtocolVersion != proto.ProtocolVersion {
		return false, fmt.Errorf(
			"protocol mismatch: kernel speaks %q, client speaks %q",
			info.ProtocolVersion, proto.ProtocolVersion,
		)
	}
	return true, nil
}

// unreachable 报告错误是否只说明内核还没有开始监听。
func unreachable(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return connect.CodeOf(err) == connect.CodeUnavailable
}

// startKernel 启动独立的 `egent serve` 进程，输出写入内核日志文件。
//
// 内核自己用数据目录锁保证单实例：两个客户端同时启动时，后启动的进程取不到锁
// 会立即退出，两个客户端最终连接到先启动的那个内核。
func startKernel(cfg config.Config, addr string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("serve: locate executable: %w", err)
	}
	path := logPath(cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("serve: create log directory: %w", err)
	}
	logFile, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("serve: open kernel log: %w", err)
	}
	defer logFile.Close()

	command := exec.Command(exe, "serve")
	command.Env = append(os.Environ(), "EGENT_SERVE_ADDR="+addr)
	command.Stdout = logFile
	command.Stderr = logFile
	command.SysProcAttr = detached()
	if err := command.Start(); err != nil {
		return fmt.Errorf("serve: start kernel: %w", err)
	}
	// 内核独立于客户端生命周期，父进程不回收它的退出状态。
	if err := command.Process.Release(); err != nil {
		return fmt.Errorf("serve: release kernel process: %w", err)
	}
	return nil
}

// logPath 返回共享内核的日志文件路径。
func logPath(cfg config.Config) string {
	if cfg.Logging.Path != "" {
		return cfg.Logging.Path
	}
	return filepath.Join(os.TempDir(), "egent.log")
}
