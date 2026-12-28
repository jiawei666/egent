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
	"github.com/jiawei666/egent/pkg/buildid"
	"github.com/jiawei666/egent/proto"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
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
//
// 已经在跑的内核若不是当前可执行文件启动的，先停掉它再启动本构建的内核：内核会
// 脱离父进程继续驻留，不换掉的话改了代码也连在上一次构建的内核上，行为与源码不符。
func Connect(ctx context.Context, cfg config.Config) (*Client, error) {
	return connectKernel(ctx, cfg, true)
}

// EnsureRunning 供手机后台服务使用，缺少内核才启动，不替换其他客户端正在使用的兼容内核。
func EnsureRunning(ctx context.Context, cfg config.Config) error {
	_, err := connectKernel(ctx, cfg, false)
	return err
}

// KernelReady 只检查指定回环地址的内核协议，不受查询终端开发环境的端口影响。
func KernelReady(ctx context.Context, port int) error {
	info, err := probe(ctx, New(nil, fmt.Sprintf("http://127.0.0.1:%d", port)))
	if err != nil {
		return err
	}
	if info == nil {
		return fmt.Errorf("内核未响应，端口 %d", port)
	}
	return nil
}

func connectKernel(ctx context.Context, cfg config.Config, replace bool) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	addr, err := kernelAddr()
	if err != nil {
		return nil, err
	}
	c := New(nil, "http://"+addr)

	info, err := probe(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("serve: kernel at %s is not usable: %w", addr, err)
	}
	if info != nil {
		if !replace || buildMatches(info) {
			return c, nil
		}
		if err := stopKernel(ctx, c, addr, info); err != nil {
			return nil, err
		}
	}

	if err := startKernel(cfg, addr); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(startupTimeout)
	for {
		info, err := probe(ctx, c)
		if err != nil {
			return nil, fmt.Errorf("serve: kernel at %s is not usable: %w", addr, err)
		}
		// 数据目录锁保证只有一个内核：这里应答的就是刚启动的那个，或者并发的
		// 另一个客户端抢先启动的同一个构建的内核。
		if info != nil {
			return c, nil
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

// AttachRunningKernel 只连接已经在运行的内核，不启动新的，也不替换旧构建的内核。
//
// 停止内核（`egent shutdown`）与诊断旧内核要用它：否则新旧构建不一致时，连停掉
// 它的入口都打不开。内核没有运行时返回 (nil, nil)。
func AttachRunningKernel(ctx context.Context) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	addr, err := kernelAddr()
	if err != nil {
		return nil, err
	}
	c := New(nil, "http://"+addr)
	info, err := probe(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("serve: kernel at %s is not usable: %w", addr, err)
	}
	if info == nil {
		return nil, nil
	}
	return c, nil
}

// kernelAddr 返回并校验内核地址：只接受回环地址。
func kernelAddr() (string, error) {
	addr := config.DefaultAddr()
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" || !config.Loopback(host) {
		return "", fmt.Errorf("serve: invalid kernel address %q", addr)
	}
	return addr, nil
}

// probe 探测内核：就绪时返回它的信息，没有进程监听时返回 (nil, nil)。
//
// 协议版本不一致直接报错：那种内核连请求形状都可能不同，既不能换掉也不能继续用。
func probe(ctx context.Context, c *Client) (*egentv2.GetInfoResponse, error) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	response, err := c.system.GetInfo(probeCtx, connect.NewRequest(&egentv2.GetInfoRequest{}))
	if err != nil {
		if unreachable(err) {
			return nil, nil
		}
		return nil, err
	}
	info := response.Msg
	if info.GetProtocolVersion() != proto.ProtocolVersion {
		return nil, fmt.Errorf(
			"protocol mismatch: kernel speaks %q, client speaks %q",
			info.GetProtocolVersion(), proto.ProtocolVersion,
		)
	}
	return info, nil
}

// buildMatches 报告内核是不是当前可执行文件启动的。
//
// 任一侧给不出标识时不做判断：宁可照常连上，也不要因为取不到可执行文件信息挡住连接。
func buildMatches(info *egentv2.GetInfoResponse) bool {
	local := buildid.Self()
	return local == "" || info.GetBuildId() == "" || info.GetBuildId() == local
}

// stopKernel 等旧内核退出。停止监听后它还要清理运行中的轮次、MCP 和追踪，
// 直到关闭数据库才会释放数据目录锁。没有进程号时只能按监听地址判断。
func stopKernel(
	ctx context.Context,
	c *Client,
	addr string,
	info *egentv2.GetInfoResponse,
) error {
	_, err := c.system.Shutdown(ctx, connect.NewRequest(&egentv2.ShutdownRequest{
		KernelInstanceId: info.GetKernelInstanceId(),
	}))
	if err != nil && !unreachable(err) {
		return fmt.Errorf(
			"serve: stop kernel built from another binary (pid %d): %w",
			info.GetPid(), err,
		)
	}
	deadline := time.Now().Add(startupTimeout)
	for {
		existing, err := probe(ctx, c)
		if err != nil {
			return fmt.Errorf("serve: kernel at %s is not usable: %w", addr, err)
		}
		if existing == nil && (info.GetPid() == 0 || processExited(info.GetPid())) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf(
				"serve: kernel pid %d built from another binary did not exit in %s; "+
					"stop it with `egent shutdown`",
				info.GetPid(), startupTimeout,
			)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(startupPoll):
		}
	}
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
