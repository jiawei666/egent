// Package main 装配 egent 的模型、工具、Runtime 和终端界面。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/llm"
	"github.com/jiawei666/egent/observability"
	"github.com/jiawei666/egent/prompts"
	"github.com/jiawei666/egent/runtime"
	"github.com/jiawei666/egent/storage/sqlite/database"
	"github.com/jiawei666/egent/tools"
	"github.com/jiawei666/egent/ui/tui"
)

const (
	// agentName 是主 Agent 在 Runtime 中的稳定注册名称。
	agentName = "main"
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

// run 完成全部依赖装配，并在 TUI 退出时关闭追踪和数据库。
func run(ctx context.Context) (runErr error) {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	startedAt := time.Now()

	logPath, err := filepath.Abs(cfg.Logging.Path)
	if err != nil {
		return fmt.Errorf("resolve log path: %w", err)
	}
	workingDirectory, err := filepath.Abs(cfg.Tools.WorkingDirectory)
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	closeLog, err := setupProcessLog(logPath)
	if err != nil {
		return err
	}
	defer func() {
		if runErr != nil {
			slog.Error("egent stopped with error", "error", runErr)
		}
		slog.Info("egent stopped")
		if closeErr := closeLog(); closeErr != nil {
			runErr = errors.Join(runErr, closeErr)
		}
	}()
	slog.Info(
		"egent starting",
		"pid", os.Getpid(),
		"provider", string(cfg.LLM.Provider),
		"model", cfg.LLM.Model,
		"database", cfg.SQLite.Path,
		"config_file", cfg.File,
		"workdir", cfg.Tools.WorkingDirectory,
		"trace_enabled", cfg.Observability.Enabled,
		"log_path", logPath,
	)

	db, err := database.Open(ctx)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			runErr = errors.Join(runErr, closeErr)
		}
	}()

	model, err := llm.New()
	if err != nil {
		return fmt.Errorf("create model: %w", err)
	}
	registry, err := tools.New()
	if err != nil {
		return fmt.Errorf("create tools: %w", err)
	}
	systemPrompt, err := prompts.BuildSystemPrompt(prompts.SystemOptions{
		UpdatePlan: registry.Has(domain.PlanToolName),
	})
	if err != nil {
		return err
	}
	runtimeContext, err := prompts.BuildRuntimeContext(prompts.RuntimeOptions{
		WorkingDirectory: workingDirectory,
		Shell:            "bash",
		StartedAt:        startedAt,
	})
	if err != nil {
		return err
	}
	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   cfg.LLM.ContextWindow,
			MaxOutputTokens: cfg.LLM.MaxTokens,
		},
		TriggerRatio:       cfg.Context.TriggerRatio,
		HeadroomRatio:      cfg.Context.HeadroomRatio,
		RetainRatio:        cfg.Context.RetainRatio,
		ToolResultMaxBytes: cfg.Context.ToolResultMaxBytes,
		SummaryMaxTokens:   cfg.Context.SummaryMaxTokens,
	})
	if err != nil {
		return fmt.Errorf("create context manager: %w", err)
	}

	middlewares := make([]agent.Middleware, 0, 1)
	summarizerModel := model
	if cfg.Observability.Enabled {
		traceProvider, traceErr := observability.New(ctx, observability.Config{
			Endpoint:       cfg.Observability.Endpoint,
			PublicKey:      cfg.Observability.PublicKey,
			SecretKey:      cfg.Observability.SecretKey,
			ServiceName:    cfg.Observability.ServiceName,
			CaptureContent: cfg.Observability.CaptureContent,
			SampleRatio:    cfg.Observability.SampleRatio,
		})
		if traceErr != nil {
			return fmt.Errorf("create trace provider: %w", traceErr)
		}
		middlewares = append(middlewares, traceProvider.Middleware())
		summarizerModel = traceProvider.WrapLLM(model, "generation compaction")
		defer func() {
			shutdownContext, cancel := context.WithTimeout(
				context.Background(),
				10*time.Second,
			)
			defer cancel()
			if shutdownErr := traceProvider.Shutdown(shutdownContext); shutdownErr != nil {
				runErr = errors.Join(runErr, shutdownErr)
			}
		}()
	}

	summarizer := contextmgr.NewLLMSummarizer(summarizerModel, cfg.LLM.Model)
	worker, err := agent.NewReActAgent(agent.ReActConfig{
		Name:                 agentName,
		Description:          "egent terminal coding agent",
		Instruction:          systemPrompt,
		RuntimeContext:       runtimeContext,
		ModelName:            cfg.LLM.Model,
		Model:                model,
		Tools:                registry,
		Middlewares:          middlewares,
		ContextManager:       contextManager,
		Summarizer:           summarizer,
		MessageRepository:    db.Messages,
		CompactionRepository: db.Compactions,
		MaxTokens:            cfg.LLM.MaxTokens,
		Streaming:            true,
		WebSearch:            cfg.LLM.WebSearch,
		MaxParallelToolCalls: 8,
		MaxSteps:             100,
	})
	if err != nil {
		return fmt.Errorf("create agent: %w", err)
	}

	manager := runtime.NewManagerWithRepositories(
		db.Sessions,
		db.Messages,
		db.Compactions,
	)
	if err := manager.RegisterAgent(runtime.AgentRegistration{Agent: worker}); err != nil {
		return fmt.Errorf("register agent: %w", err)
	}

	uiErr := tui.Run(ctx, manager, tui.Options{
		AgentName:          agentName,
		SessionTitle:       "New session",
		InitialInstruction: systemPrompt,
		ModelName:          cfg.LLM.Model,
		ContextWindow:      cfg.LLM.ContextWindow,
		WorkingDirectory:   workingDirectory,
		LogPath:            logPath,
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
	fmt.Fprintln(stdout, "fill in llm.model and llm.api_key, then run egent")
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
`)
}

// setupProcessLog 把标准日志和 slog 输出切换到追加写入的进程日志文件。
func setupProcessLog(path string) (func() error, error) {
	if path == "" {
		return func() error { return nil }, nil
	}
	directory := filepath.Dir(path)
	if directory != "." {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return nil, fmt.Errorf("create log directory: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open process log: %w", err)
	}
	log.SetOutput(file)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.Lshortfile)
	slog.SetDefault(slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{
		AddSource: true,
		Level:     slog.LevelInfo,
	})))
	return file.Close, nil
}
