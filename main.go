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
	"sync"
	"syscall"
	"time"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/llm"
	"github.com/jiawei666/egent/mcp"
	"github.com/jiawei666/egent/observability"
	"github.com/jiawei666/egent/prompts"
	"github.com/jiawei666/egent/runtime"
	"github.com/jiawei666/egent/skills"
	"github.com/jiawei666/egent/storage/sqlite/database"
	"github.com/jiawei666/egent/tools"
	"github.com/jiawei666/egent/ui/tui"
)

const (
	// maxParallelToolCalls 是单个模型步骤内并发工具调用的上限。
	maxParallelToolCalls = 8
	// traceShutdownTimeout 是关闭链路追踪的最长等待时间。
	traceShutdownTimeout = 10 * time.Second
	// mcpShutdownTimeout 是退出时等待后台 MCP 加载收尾的最长时间。
	mcpShutdownTimeout = 5 * time.Second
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

// application 保存一次运行装配出的共享依赖。
type application struct {
	// cfg 是已加载的运行配置。
	cfg config.Config
	// startedAt 是本次进程启动时间。
	startedAt time.Time
	// logPath 是进程日志的绝对路径。
	logPath string
	// workingDirectory 是工具使用的绝对工作目录。
	workingDirectory string
	// db 是提供各实体仓储的 SQLite 数据库。
	db *database.Database
	// model 是主语言模型实现。
	model domain.LLM
	// systemPrompt 是稳定的系统提示词。
	systemPrompt string
	// runtimeContext 是宿主环境和 AGENTS.md 上下文。
	runtimeContext string
	// runtimeContexts 按工作目录缓存运行时上下文，供跨目录会话复用。
	runtimeContexts map[string]string
	// runtimeContextMu 保护 runtimeContexts 的并发读写。
	runtimeContextMu sync.Mutex
	// contextConfig 是主/子 Agent 共用的上下文策略。
	contextConfig contextmgr.Config
	// summarizer 负责生成压缩摘要。
	summarizer *contextmgr.LLMSummarizer
	// middlewares 是按注册顺序应用的中间件。
	middlewares []agent.Middleware
	// skills 是本次启动可用的技能目录。
	skills *skills.Catalog
	// mcpClient 保存 MCP 服务器连接，未配置或加载中时为空。
	mcpClient *mcp.Client
	// mcpMu 保护 mcpClient 的跨 goroutine 读写。
	mcpMu sync.Mutex
	// mcpLoading 表示 MCP 仍在后台连接，加载完成前 TUI 不允许启动轮次。
	mcpLoading bool
	// mcpReady 在后台 MCP 加载结束后投递一次结果。
	mcpReady chan tui.MCPLoadResult
	// mcpDone 在后台加载协程退出时关闭。
	mcpDone chan struct{}
	// shutdownTrace 关闭链路追踪，未启用追踪时为空。
	shutdownTrace func(context.Context) error
	// closeLog 关闭进程日志文件。
	closeLog func() error
}

// run 装配运行依赖、启动 TUI，并在退出时关闭追踪和数据库。
func run(ctx context.Context) (runErr error) {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	app, err := newApplication(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() {
		if runErr != nil {
			slog.Error("egent stopped with error", "error", runErr)
		}
		slog.Info("egent stopped")
		runErr = errors.Join(runErr, app.close())
	}()

	manager, err := app.newManager(ctx)
	if err != nil {
		return err
	}
	return app.runTUI(ctx, manager)
}

// newApplication 初始化日志、数据库、模型、提示词和观测依赖。
//
// 初始化中途失败时按已创建资源的逆序清理，避免遗留日志文件或数据库连接。
func newApplication(
	ctx context.Context,
	cfg config.Config,
) (_ *application, runErr error) {
	app := &application{cfg: cfg, startedAt: time.Now()}

	var err error
	app.logPath, err = filepath.Abs(cfg.Logging.Path)
	if err != nil {
		return nil, fmt.Errorf("resolve log path: %w", err)
	}
	app.workingDirectory, err = filepath.Abs(cfg.Tools.WorkingDirectory)
	if err != nil {
		return nil, fmt.Errorf("resolve working directory: %w", err)
	}
	closeLog, err := setupProcessLog(app.logPath)
	if err != nil {
		return nil, err
	}
	app.closeLog = closeLog
	defer func() {
		if runErr != nil {
			runErr = errors.Join(runErr, app.close())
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
		"log_path", app.logPath,
	)

	app.db, err = database.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	app.model, err = llm.New()
	if err != nil {
		return nil, fmt.Errorf("create model: %w", err)
	}
	app.systemPrompt, err = prompts.BuildSystemPrompt()
	if err != nil {
		return nil, err
	}
	homeDirectory, err := os.UserHomeDir()
	if err != nil {
		slog.Warn("resolve home directory for skills", "error", err)
		homeDirectory = ""
	}
	app.skills, err = skills.Load(skills.Options{
		WorkingDirectory: app.workingDirectory,
		HomeDirectory:    homeDirectory,
	})
	if err != nil {
		return nil, err
	}
	slog.Info("skills loaded", "count", len(app.skills.List()))
	app.runtimeContext, err = prompts.BuildRuntimeContext(prompts.RuntimeOptions{
		WorkingDirectory: app.workingDirectory,
		Shell:            "bash",
		StartedAt:        app.startedAt,
		SkillsCatalog:    app.skills.PromptSection(),
	})
	if err != nil {
		return nil, err
	}
	app.runtimeContexts = map[string]string{
		app.workingDirectory: app.runtimeContext,
	}
	app.contextConfig = contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   cfg.LLM.ContextWindow,
			MaxOutputTokens: cfg.LLM.MaxTokens,
		},
		TriggerRatio:       cfg.Context.TriggerRatio,
		HeadroomRatio:      cfg.Context.HeadroomRatio,
		RetainRatio:        cfg.Context.RetainRatio,
		ToolResultMaxBytes: cfg.Context.ToolResultMaxBytes,
		SummaryMaxTokens:   cfg.Context.SummaryMaxTokens,
	}
	summarizerModel, err := app.attachObservability(ctx)
	if err != nil {
		return nil, err
	}
	app.summarizer = contextmgr.NewLLMSummarizer(summarizerModel, cfg.LLM.Model)
	return app, nil
}

// attachObservability 按配置创建链路追踪，并返回压缩摘要使用的模型。
func (a *application) attachObservability(ctx context.Context) (domain.LLM, error) {
	if !a.cfg.Observability.Enabled {
		return a.model, nil
	}
	provider, err := observability.New(ctx, observability.Config{
		Endpoint:       a.cfg.Observability.Endpoint,
		PublicKey:      a.cfg.Observability.PublicKey,
		SecretKey:      a.cfg.Observability.SecretKey,
		ServiceName:    a.cfg.Observability.ServiceName,
		CaptureContent: a.cfg.Observability.CaptureContent,
		SampleRatio:    a.cfg.Observability.SampleRatio,
	})
	if err != nil {
		return nil, fmt.Errorf("create trace provider: %w", err)
	}
	a.middlewares = append(a.middlewares, provider.Middleware())
	a.shutdownTrace = provider.Shutdown
	return provider.WrapLLM(a.model, "generation compaction"), nil
}

// close 按启动的逆序关闭 MCP 连接、链路追踪、数据库和进程日志。
func (a *application) close() error {
	var closeErr error
	if a.mcpDone != nil {
		select {
		case <-a.mcpDone:
		case <-time.After(mcpShutdownTimeout):
			slog.Warn("mcp loading did not stop in time")
		}
	}
	a.mcpMu.Lock()
	mcpClient := a.mcpClient
	a.mcpClient = nil
	a.mcpMu.Unlock()
	if mcpClient != nil {
		closeErr = errors.Join(closeErr, mcpClient.Close())
	}
	if a.shutdownTrace != nil {
		ctx, cancel := context.WithTimeout(
			context.Background(),
			traceShutdownTimeout,
		)
		closeErr = errors.Join(closeErr, a.shutdownTrace(ctx))
		cancel()
		a.shutdownTrace = nil
	}
	if a.db != nil {
		closeErr = errors.Join(closeErr, a.db.Close())
		a.db = nil
	}
	if a.closeLog != nil {
		closeErr = errors.Join(closeErr, a.closeLog())
		a.closeLog = nil
	}
	return closeErr
}

// agentSpec 描述两个 Agent 之间的差异项。
type agentSpec struct {
	// description 是面向调用方的 Agent 描述。
	description string
	// instruction 是该 Agent 使用的系统提示词。
	instruction string
	// tools 是该 Agent 可调用的工具注册表。
	tools *domain.ToolRegistry
	// context 是该 Agent 使用的上下文管理器。
	context *contextmgr.Manager
}

// runtimeContextFor 按会话工作目录返回运行时上下文。
//
// 同一目录只构建一次并缓存：AGENTS.md 与宿主环境说明在会话生命周期内保持
// 稳定，避免每个步骤都重复读文件。
func (a *application) runtimeContextFor(workingDirectory string) string {
	if workingDirectory == "" {
		return a.runtimeContext
	}
	a.runtimeContextMu.Lock()
	defer a.runtimeContextMu.Unlock()
	if cached, ok := a.runtimeContexts[workingDirectory]; ok {
		return cached
	}
	built, err := prompts.BuildRuntimeContext(prompts.RuntimeOptions{
		WorkingDirectory: workingDirectory,
		Shell:            "bash",
		StartedAt:        a.startedAt,
		SkillsCatalog:    a.skills.PromptSection(),
	})
	if err != nil {
		slog.Warn(
			"build runtime context for session directory failed",
			"working_directory", workingDirectory,
			"error", err,
		)
		return ""
	}
	a.runtimeContexts[workingDirectory] = built
	return built
}

// newAgent 用共享依赖创建 ReAct Agent。
func (a *application) newAgent(spec agentSpec) (*agent.ReActAgent, error) {
	return agent.NewReActAgent(agent.ReActConfig{
		Description:          spec.description,
		Instruction:          spec.instruction,
		RuntimeContext:       a.runtimeContext,
		RuntimeContextFor:    a.runtimeContextFor,
		ModelName:            a.cfg.LLM.Model,
		Model:                a.model,
		Tools:                spec.tools,
		Middlewares:          a.middlewares,
		ContextManager:       spec.context,
		Summarizer:           a.summarizer,
		MessageRepository:    a.db.Messages,
		CompactionRepository: a.db.Compactions,
		MaxTokens:            a.cfg.LLM.MaxTokens,
		Streaming:            true,
		WebSearch:            a.cfg.LLM.WebSearch,
		MaxParallelToolCalls: maxParallelToolCalls,
		StepBudgetWarnings:   a.cfg.Agent.StepBudgetWarnings,
	})
}

// newAgentFactory 创建按会话工具注册表构造 Agent 的工厂。
//
// 上下文管理器按 Agent 类型共享，保留 token 估算校准。
func (a *application) newAgentFactory(
	spec agentSpec,
) func(tools *domain.ToolRegistry) (agent.Agent, error) {
	return func(tools *domain.ToolRegistry) (agent.Agent, error) {
		sessionSpec := spec
		sessionSpec.tools = tools
		return a.newAgent(sessionSpec)
	}
}

// newManager 创建主/子 Agent，注册工具和 subagent 入口，返回可用的 Runtime。
func (a *application) newManager(ctx context.Context) (*runtime.Manager, error) {
	mainToolRegistry, err := tools.New()
	if err != nil {
		return nil, fmt.Errorf("create tools: %w", err)
	}
	// 子 Agent 使用独立的工具注册表，只包含内置编码工具，
	// 避免子轮次再次拿到 subagent 工具形成无限嵌套。
	subagentToolRegistry, err := tools.New()
	if err != nil {
		return nil, fmt.Errorf("create subagent tools: %w", err)
	}

	// 没有发现技能时不注册 skill 工具，避免向模型暴露无法使用的入口。
	if !a.skills.Empty() {
		skillTool := skills.NewTool(a.skills)
		if err := mainToolRegistry.Register(skillTool); err != nil {
			return nil, fmt.Errorf("register skill tool: %w", err)
		}
		if err := subagentToolRegistry.Register(skillTool); err != nil {
			return nil, fmt.Errorf("register subagent skill tool: %w", err)
		}
	}

	mainContextManager, err := contextmgr.NewManager(a.contextConfig)
	if err != nil {
		return nil, fmt.Errorf("create context manager: %w", err)
	}
	mainAgent, err := a.newAgent(agentSpec{
		description: "egent terminal coding agent",
		instruction: a.systemPrompt,
		tools:       mainToolRegistry,
		context:     mainContextManager,
	})
	if err != nil {
		return nil, fmt.Errorf("create agent: %w", err)
	}

	subagentContextManager, err := contextmgr.NewManager(a.contextConfig)
	if err != nil {
		return nil, fmt.Errorf("create subagent context manager: %w", err)
	}
	subagentAgent, err := a.newAgent(agentSpec{
		description: "egent subagent",
		instruction: prompts.BuildSubagentInstruction(a.systemPrompt),
		tools:       subagentToolRegistry,
		context:     subagentContextManager,
	})
	if err != nil {
		return nil, fmt.Errorf("create subagent: %w", err)
	}

	manager := runtime.NewManagerWithRepositories(
		a.db.Sessions,
		a.db.Messages,
		a.db.Compactions,
	)
	for _, registration := range []runtime.AgentRegistration{
		{
			Type:  domain.AgentTypeMain,
			Agent: mainAgent,
			Tools: mainToolRegistry,
			NewAgent: a.newAgentFactory(agentSpec{
				description: "egent terminal coding agent",
				instruction: a.systemPrompt,
				context:     mainContextManager,
			}),
		},
		{
			Type:  domain.AgentTypeSub,
			Agent: subagentAgent,
			Tools: subagentToolRegistry,
			NewAgent: a.newAgentFactory(agentSpec{
				description: "egent subagent",
				instruction: prompts.BuildSubagentInstruction(a.systemPrompt),
				context:     subagentContextManager,
			}),
		},
	} {
		if err := manager.RegisterAgent(registration); err != nil {
			return nil, fmt.Errorf("register agent: %w", err)
		}
	}

	// 主 Agent 持有 subagent 工具，可以在轮次中动态启动子任务；
	// 工具在 TUI 启动前注册完成，之后工具集合保持稳定。
	subagentTool, err := runtime.NewSubagentTool(manager, runtime.SubagentToolConfig{
		ToolName:  "subagent",
		AgentType: domain.AgentTypeSub,
		Description: "Delegate an independent, self-contained task to a child agent " +
			"running in its own session. Returns a child turn id immediately; the " +
			"child reports progress and final results with the shared send_message tool.",
	})
	if err != nil {
		return nil, fmt.Errorf("create subagent tool: %w", err)
	}
	if err := mainToolRegistry.Register(subagentTool); err != nil {
		return nil, fmt.Errorf("register subagent tool: %w", err)
	}
	// 父子 Agent 共用同一个 send_message 工具：target 填 parent/main 时发给
	// 父 Agent，填子轮次标识时发给对应子代理。
	sendMessageTool := runtime.NewSendMessageTool(manager)
	if err := mainToolRegistry.Register(sendMessageTool); err != nil {
		return nil, fmt.Errorf("register send_message tool: %w", err)
	}
	if err := subagentToolRegistry.Register(sendMessageTool); err != nil {
		return nil, fmt.Errorf("register subagent send_message tool: %w", err)
	}
	if err := mainToolRegistry.Register(runtime.NewCloseSubagentTool(manager)); err != nil {
		return nil, fmt.Errorf("register close_subagent tool: %w", err)
	}

	// 后台加载必须放在所有同步注册之后：ToolRegistry 没有锁，协程只能在
	// 同步注册全部完成后才开始写，之后到首个轮次之前也不会再有人读它。
	a.startMCPLoad(ctx, mainToolRegistry, subagentToolRegistry)
	return manager, nil
}

// startMCPLoad 在后台连接 MCP 服务器，不阻塞界面启动。
//
// 工具在加载完成后一次性注册。TUI 在收到结果前禁止启动轮次，因此工具集合在
// 任何轮次读取注册表之前就已经确定，不会出现边用边改的竞态。
func (a *application) startMCPLoad(
	ctx context.Context,
	mainRegistry *domain.ToolRegistry,
	subagentRegistry *domain.ToolRegistry,
) {
	if len(a.cfg.MCP.Servers) == 0 {
		return
	}
	a.mcpLoading = true
	a.mcpReady = make(chan tui.MCPLoadResult, 1)
	a.mcpDone = make(chan struct{})

	go func() {
		defer close(a.mcpDone)
		a.mcpReady <- a.loadMCP(ctx, mainRegistry, subagentRegistry)
	}()
}

// loadMCP 连接服务器、注册工具并返回可展示的结果。
func (a *application) loadMCP(
	ctx context.Context,
	mainRegistry *domain.ToolRegistry,
	subagentRegistry *domain.ToolRegistry,
) tui.MCPLoadResult {
	client, err := mcp.New(ctx, a.cfg.MCP, mcp.Options{Version: version})
	if err != nil {
		slog.Error("mcp load failed", "error", err)
		return tui.MCPLoadResult{Err: err}
	}

	for _, tool := range client.Tools() {
		if err := mainRegistry.Register(tool); err != nil {
			_ = client.Close()
			return tui.MCPLoadResult{
				Err: fmt.Errorf("register mcp tool: %w", err),
			}
		}
		if err := subagentRegistry.Register(tool); err != nil {
			_ = client.Close()
			return tui.MCPLoadResult{
				Err: fmt.Errorf("register subagent mcp tool: %w", err),
			}
		}
	}

	a.mcpMu.Lock()
	a.mcpClient = client
	a.mcpMu.Unlock()

	slog.Info(
		"mcp tools registered",
		"servers", client.Servers(),
		"tools", len(client.Tools()),
	)
	return tui.MCPLoadResult{
		ReadyServers: len(client.Servers()),
		Tools:        len(client.Tools()),
		Failures:     a.mcpFailures(),
	}
}

// mcpFailures 返回未连接成功的 MCP 服务器说明，供欢迎页展示。
func (a *application) mcpFailures() []string {
	a.mcpMu.Lock()
	client := a.mcpClient
	a.mcpMu.Unlock()
	if client == nil {
		return nil
	}
	failures := make([]string, 0, len(client.Failures()))
	for _, failure := range client.Failures() {
		failures = append(
			failures,
			fmt.Sprintf("%s（%v）", failure.Name, failure.Err),
		)
	}
	return failures
}

// runTUI 启动终端界面，并把取消视为正常退出。
func (a *application) runTUI(ctx context.Context, manager *runtime.Manager) error {
	uiErr := tui.Run(ctx, manager, tui.Options{
		AgentType:          domain.AgentTypeMain,
		SessionTitle:       "New session",
		InitialInstruction: a.systemPrompt,
		ModelName:          a.cfg.LLM.Model,
		ContextWindow:      a.cfg.LLM.ContextWindow,
		WorkingDirectory:   a.workingDirectory,
		LogPath:            a.logPath,
		Skills:             a.skills,
		MCPLoading:         a.mcpLoading,
		MCPReady:           a.mcpReady,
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
