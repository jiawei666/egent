// Package main 是 egent 的启动入口：处理一次性命令，用 app 包装配依赖并启动 TUI。
//
// 命令行解析与一次性执行在 cli 包，这里只保留进程生命周期、退出码和 TUI 装配。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jiawei666/egent/app"
	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/contract"
	"github.com/jiawei666/egent/core/runtime"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/entry/cli"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/jiawei666/egent/ui/tui"
)

// version 是发布时通过 -ldflags 注入的版本号。
var version = "dev"

// main 建立可取消的应用生命周期，处理一次性命令或运行 TUI。
func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	if handled, err := cli.Run(ctx, os.Args[1:], version, os.Stdout, os.Stderr); handled {
		exitFor(err)
		return
	}

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "egent:", err)
		os.Exit(1)
	}
}

// exitFor 按一次性命令的错误类型选择退出码。
//
// 脚本和 CI 靠退出码区分「轮次正常结束」和「轮次失败」，所以这里固定为
// 0 完成、1 失败、2 用法错误、130 被信号中断。
func exitFor(err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, apperrors.ErrCLIUsage):
		fmt.Fprintln(os.Stderr, "egent:", err)
		os.Exit(2)
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "egent: interrupted")
		os.Exit(130)
	default:
		fmt.Fprintln(os.Stderr, "egent:", err)
		os.Exit(1)
	}
}

// run 装配运行依赖、启动 TUI，并在退出时关闭追踪和数据库。
func run(ctx context.Context) (runErr error) {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	application, err := app.New(ctx, cfg, app.Options{Version: version})
	if err != nil {
		return err
	}
	defer func() {
		if runErr != nil {
			slog.Error("egent stopped with error", "error", runErr)
		}
		slog.Info("egent stopped")
		runErr = errors.Join(runErr, application.Close())
	}()

	manager, err := application.Manager(ctx)
	if err != nil {
		return err
	}
	return runTUI(ctx, application, manager)
}

// runTUI 启动终端界面，并把取消视为正常退出。
func runTUI(
	ctx context.Context,
	application *app.Application,
	manager *runtime.Manager,
) error {
	uiErr := tui.Run(ctx, app.NewTUIClient(manager), contract.Options{
		AgentType:          domain.AgentTypeMain,
		SessionTitle:       "New session",
		InitialInstruction: application.SystemPrompt(),
		ModelName:          application.CurrentModel(),
		ContextWindow:      application.CurrentContextWindow(),
		ModelSwitcher:      application,
		WorkingDirectory:   application.WorkingDirectory(),
		LogPath:            application.LogPath(),
		SkillsFor:          application.SkillsFor,
		MCPLoading:         application.MCPLoading(),
		MCPReady:           application.MCPReady(),
	})
	if errors.Is(uiErr, context.Canceled) {
		slog.Info("tui canceled")
		return nil
	}
	if uiErr != nil {
		slog.Error("tui failed", "error", uiErr)
	}
	return uiErr
}
