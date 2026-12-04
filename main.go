// Package main 是 egent 的启动入口：处理一次性命令，用 app 包装配依赖并启动 TUI。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jiawei666/egent/app"
	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
	"github.com/jiawei666/egent/ui/tui"
)

// version 是发布时通过 -ldflags 注入的版本号。
var version = "dev"

// main 建立可取消的应用生命周期并运行 TUI。
func main() {
	if handled, err := runCommand(os.Args[1:], os.Stdout); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, "egent:", err)
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	if err := run(ctx); err != nil {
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
	uiErr := tui.Run(ctx, manager, tui.Options{
		AgentType:          domain.AgentTypeMain,
		SessionTitle:       "New session",
		InitialInstruction: application.SystemPrompt(),
		ModelName:          application.CurrentModel(),
		ContextWindow:      application.CurrentContextWindow(),
		ModelSwitcher:      application,
		WorkingDirectory:   application.WorkingDirectory(),
		LogPath:            application.LogPath(),
		Skills:             application.Skills(),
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

// runCommand 处理版本、帮助和配置初始化等一次性命令。
//
// 返回的 handled 为 true 表示命令已处理，调用方不应继续启动 TUI。
func runCommand(args []string, stdout io.Writer) (handled bool, err error) {
	if len(args) == 0 {
		return false, nil
	}

	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return true, nil
	case "-v", "--version", "version":
		fmt.Fprintf(stdout, "egent %s\n", version)
		return true, nil
	case "config":
		return true, runConfigCommand(args[1:], stdout)
	default:
		return true, fmt.Errorf("unknown command %q; run egent --help", args[0])
	}
}

// runConfigCommand 处理 config 子命令。
func runConfigCommand(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "init" {
		return fmt.Errorf("usage: egent config init [--force]")
	}

	force := false
	for _, arg := range args[1:] {
		switch arg {
		case "-f", "--force":
			force = true
		default:
			return fmt.Errorf(
				"unknown option %q; usage: egent config init [--force]",
				arg,
			)
		}
	}

	path, err := config.InitFile(force)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote config template to %s\n", path)
	fmt.Fprintln(stdout, "fill in llm.api_key, then run egent")
	return nil
}

// printUsage 输出一次性命令的帮助信息。
func printUsage(stdout io.Writer) {
	fmt.Fprint(stdout, `egent - terminal coding agent

Usage:
  egent                  start the terminal UI
  egent config init      write the default config template
  egent --version        print the version
  egent --help           show this help

Configuration:
  config file: ~/.egent/config.json (created on first user-mode run)
  dev mode:    ./.env containing EGENT_* is used as-is, without the config file
  priority:    environment variables > ./.env > config.json
  model:       optional; picked from EGENT_LLM_MODEL, the local selection, then the provider model list
`)
}
