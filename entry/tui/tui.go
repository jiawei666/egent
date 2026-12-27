package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/entry/client"
)

// mcpPollInterval 是界面等待后台工具加载时查询内核的间隔。
//
// 界面在加载期间先把输入框显示出来并拦住提交，所以内核一就绪就该尽快放行；
// 每次查询只是一次本机 GetInfo（毫秒以下），200ms 让内核就绪后最多再等一个
// 间隔界面就能提交。MCP 握手本身的耗时在数百毫秒到数十秒之间，主要花在子进程
// 启动和工具发现上，更密的间隔换不来感知上的差别，只会多出无谓的进程间请求。
const mcpPollInterval = 200 * time.Millisecond

// Start 连接共享内核并启动终端界面，退出时只断开当前终端的连接。
func Start(ctx context.Context, version string) error {
	// 客户端日志不能写进全屏界面，内核日志由服务进程记录。
	slog.SetDefault(slog.New(slog.DiscardHandler))
	cfg, err := config.Load(version)
	if err != nil {
		return err
	}
	c, err := client.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer c.Disconnect()
	options, err := tuiOptions(ctx, c, cfg)
	if err != nil {
		return err
	}
	err = run(ctx, c, options)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// tuiOptions 使用当前终端的工作目录和技能，模型、日志与 MCP 状态来自共享内核。
func tuiOptions(ctx context.Context, c *client.Client, cfg config.Config) (Options, error) {
	directory, err := filepath.Abs(cfg.Tools.WorkingDirectory)
	if err != nil {
		return Options{}, fmt.Errorf("resolve working directory: %w", err)
	}
	info, err := c.GetInfo(ctx)
	if err != nil {
		return Options{}, err
	}
	models, err := c.ModelSwitcher(ctx)
	if err != nil {
		return Options{}, err
	}
	return Options{
		ModelName:        models.CurrentModel(),
		ContextWindow:    models.CurrentContextWindow(),
		ModelSwitcher:    models,
		WorkingDirectory: directory,
		LogPath:          info.LogPath,
		// Connect 只保证内核进程就绪，不等工具加载完成：界面要先把输入框显示
		// 出来，所以把内核当下的加载状态如实交给界面，由界面在加载期间拦住提交。
		MCPLoading: info.MCPLoading,
		MCPReady:   mcpReady(ctx, c, info),
	}, nil
}

// mcpReady 返回界面等待的 MCP 加载结果通道。
//
// 已经就绪时直接投递当前快照，不额外等待；仍在加载时在后台按 mcpPollInterval
// 轮询内核，就绪后投递一次结果并关闭通道。ctx 随终端退出取消，轮询协程不需要
// 界面另行回收。
func mcpReady(ctx context.Context, c *client.Client, info client.Info) <-chan client.MCPLoadResult {
	ready := make(chan client.MCPLoadResult, 1)
	if !info.MCPLoading {
		// 没有要等的东西：当前快照供界面展示连接数与失败信息。
		ready <- info.MCP
		close(ready)
		return ready
	}
	go func() {
		defer close(ready)
		// 界面靠这次投递解除加载态，所以每条出口都必须投递并关闭通道：
		// 取消、内核不可达时用 Err 说明原因，不让输入框永远锁在加载中。
		ready <- waitMCPReady(ctx, c, info.MCP)
	}()
	return ready
}

// waitMCPReady 轮询内核的工具加载状态，返回最终结果。
//
// 只用 GetInfo 的快照判断，不绕过内核自己的就绪检查：是否接受轮次仍由 StartTurn
// 决定，所以状态刚变化时最多多撞一次拒绝。
func waitMCPReady(
	ctx context.Context,
	c *client.Client,
	snapshot client.MCPLoadResult,
) client.MCPLoadResult {
	// fail 保留最后一次已知的连接数与失败说明，只补上退出原因。
	fail := func(err error) client.MCPLoadResult {
		return client.MCPLoadResult{
			ReadyServers: snapshot.ReadyServers,
			Tools:        snapshot.Tools,
			Failures:     snapshot.Failures,
			Err:          err,
		}
	}
	ticker := time.NewTicker(mcpPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-ticker.C:
		}
		info, err := c.GetInfo(ctx)
		switch {
		case ctx.Err() != nil:
			// 取消发生在查询途中：交回取消本身，不包成传输错误。
			return fail(ctx.Err())
		case err != nil:
			// 内核不可达或查询失败：放行界面并让用户看到原因，不无限加载。
			return fail(fmt.Errorf("query kernel info: %w", err))
		case !info.MCPLoading:
			return info.MCP
		default:
			snapshot = info.MCP
		}
	}
}
