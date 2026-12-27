package kernel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jiawei666/egent/application"
	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/application/model"
	"github.com/jiawei666/egent/application/tool"
	"github.com/jiawei666/egent/config"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	"github.com/jiawei666/egent/infrastructure/llm"
	"github.com/jiawei666/egent/infrastructure/mcp"
	"github.com/jiawei666/egent/infrastructure/observability"
	"github.com/jiawei666/egent/infrastructure/skills"
	"github.com/jiawei666/egent/infrastructure/sqlite"
	"github.com/jiawei666/egent/prompts"
)

const (
	// maxParallelToolCalls 是单个模型步骤内并发工具调用的上限。
	maxParallelToolCalls = 8
	// traceShutdownTimeout 是关闭链路追踪的最长等待时间。
	traceShutdownTimeout = 10 * time.Second
	// mcpShutdownTimeout 是退出时等待后台 MCP 加载收尾的最长时间。
	mcpShutdownTimeout = 5 * time.Second
)

// Start 启动本地内核。监听失败、收到信号或协议关机都按同一顺序释放资源。
func Start(ctx context.Context, version string) (runErr error) {
	cfg, err := config.Load(version)
	if err != nil {
		return err
	}
	// 监听地址只读一次，随即从本进程环境里删掉：客户端用的是 EGENT_SERVE_ADDR=...
	// 启动内核，而内核是长驻进程，工具与 MCP 子进程都会继承它的环境。留着会让在
	// 会话里跑起来的 egent 按继承的地址走而忽略自己的 .env，把另一个内核顶掉。
	addr := config.DefaultAddr()
	if err := os.Unsetenv("EGENT_SERVE_ADDR"); err != nil {
		return fmt.Errorf("clear EGENT_SERVE_ADDR: %w", err)
	}
	h, err := openHost(ctx, cfg, version)
	if err != nil {
		return err
	}
	serveCtx, stop := context.WithCancel(ctx)
	defer func() {
		stop()
		runErr = errors.Join(runErr, h.close())
	}()
	manager, err := h.newManager(serveCtx)
	if err != nil {
		return err
	}
	defer func() {
		runErr = errors.Join(runErr, manager.Shutdown(context.WithoutCancel(ctx)))
	}()
	return Run(serveCtx, Options{Addr: addr, Handler: h.handler(manager, stop)})
}

// host 保存一次运行装配出的共享依赖。
type host struct {
	// cfg 是已加载的运行配置。
	cfg config.Config
	// version 是构建版本，传给 MCP 客户端握手。
	version string
	// logPath 是进程日志的绝对路径。
	logPath string
	// workingDirectory 是工具使用的绝对工作目录。
	workingDirectory string
	// db 是提供各实体仓储的 SQLite 数据库。
	db *sqlite.Database
	// model 是主语言模型实现。
	model model.LLM
	// models 是当前选中的模型、能力限制和可切换列表。
	models *modelChoice
	// systemPrompt 是主 Agent 的稳定系统指令，包含 goal 章节。
	systemPrompt string
	// subagentPrompt 是子代理 的系统指令，不包含 goal 章节。
	subagentPrompt string
	// runtimeContext 是宿主环境和 AGENTS.md 上下文。
	runtimeContext string
	// runtimeContexts 按工作目录缓存运行时上下文，供多目录会话复用。
	runtimeContexts map[string]string
	// runtimeContextMu 保护 runtimeContexts 的并发读写。
	runtimeContextMu sync.Mutex
	// contextConfig 是主/子代理 共用的上下文策略。
	contextConfig modelcontext.Config
	// summaryModel 为压缩摘要单独记录模型调用。
	summaryModel model.LLM
	// middlewares 是按注册顺序应用的中间件。
	middlewares []agent.Middleware
	// skills 按工作目录解析技能目录，会话目录与启动目录可以不同。
	skills *skills.Resolver
	// mcpClient 保存 MCP 服务器连接，未配置或加载中时为空。
	mcpClient *mcp.Client
	// mcpMu 保护 mcpClient 的跨 goroutine 读写。
	mcpMu sync.Mutex
	// mcpLoading 表示 MCP 仍在后台连接，加载完成前内核拒绝创建会话和启动轮次。
	mcpLoading bool
	// mcpResult 保存加载结束后的结果，供协议查询工具状态。
	mcpResult mcp.LoadResult
	// mcpDone 在后台加载协程退出时关闭。
	mcpDone chan struct{}
	// shutdownTrace 关闭链路追踪，未启用追踪时为空。
	shutdownTrace func(context.Context) error
	// closeLog 关闭进程日志文件。
	closeLog func() error
}

// openHost 初始化日志、数据库、模型、提示词和观测依赖。
//
// 初始化中途失败时按已创建资源的逆序清理，避免遗留日志文件或数据库连接。
func openHost(ctx context.Context, cfg config.Config, version string) (_ *host, runErr error) {
	app := &host{cfg: cfg, version: version}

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
		"database", cfg.SQLite.Path,
		"config_file", cfg.File,
		"workdir", cfg.Tools.WorkingDirectory,
		"trace_enabled", cfg.Observability.Enabled,
		"log_path", app.logPath,
	)

	app.db, err = sqlite.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	app.model, err = llm.New()
	if err != nil {
		return nil, fmt.Errorf("create model: %w", err)
	}
	if err := app.initModelSelection(ctx); err != nil {
		return nil, err
	}
	app.systemPrompt, err = prompts.BuildSystemPrompt(prompts.SystemPromptOptions{
		Goals:     true,
		Plan:      true,
		Subagents: true,
	})
	if err != nil {
		return nil, err
	}
	subagentBase, err := prompts.BuildSystemPrompt(prompts.SystemPromptOptions{})
	if err != nil {
		return nil, err
	}
	app.subagentPrompt = prompts.BuildSubagentInstruction(subagentBase)
	homeDirectory, err := os.UserHomeDir()
	if err != nil {
		slog.Warn("resolve home directory for skills", "error", err)
		homeDirectory = ""
	}
	app.skills = skills.NewResolver(skills.Options{
		WorkingDirectory: app.workingDirectory,
		HomeDirectory:    homeDirectory,
	})
	catalog := app.skills.Catalog(app.workingDirectory)
	slog.Info("skills loaded", "count", len(catalog.List()))
	app.runtimeContext, err = prompts.BuildRuntimeContext(prompts.RuntimeOptions{
		WorkingDirectory: app.workingDirectory,
		Shell:            "bash",
		SkillsCatalog:    catalog.PromptSection(),
	})
	if err != nil {
		return nil, err
	}
	app.runtimeContexts = map[string]string{
		app.workingDirectory: app.runtimeContext,
	}
	// 上下文管理器按启动时选中的模型建立基线预算；后续每次请求仍按当前
	// 模型限制覆盖，切换模型不需要重建管理器。
	_, startupLimits := app.models.snapshot()
	app.contextConfig = modelcontext.Config{
		Model:              startupLimits,
		TriggerRatio:       cfg.Context.TriggerRatio,
		HeadroomRatio:      cfg.Context.HeadroomRatio,
		RetainRatio:        cfg.Context.RetainRatio,
		ToolResultMaxBytes: cfg.Context.ToolResultMaxBytes,
		SummaryMaxTokens:   cfg.Context.SummaryMaxTokens,
	}
	app.summaryModel, err = app.attachObservability(ctx)
	if err != nil {
		return nil, err
	}
	return app, nil
}

// attachObservability 按配置创建链路追踪，并返回压缩摘要使用的模型。
func (a *host) attachObservability(ctx context.Context) (model.LLM, error) {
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
func (a *host) close() error {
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

// runtimeContextFor 按会话工作目录返回运行时上下文。
//
// 同一目录只构建一次并缓存：AGENTS.md、技能清单和宿主环境说明在会话
// 生命周期内保持稳定，避免每个步骤都重复读盘。技能按会话目录解析，
// 会话在启动目录之外创建时也能用上该目录的项目技能。
func (a *host) runtimeContextFor(workingDirectory string) string {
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
		SkillsCatalog:    a.skills.Catalog(workingDirectory).PromptSection(),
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

// agentModel 返回该 Agent 本轮使用的模型名和能力限制。
//
// 子代理 配置了独立模型时使用它，否则跟随主 Agent 当前选中的模型。
func (a *host) agentModel(subagentModel bool) (string, modelcontext.ModelLimits) {
	name, limits := a.models.snapshot()
	if subagentModel {
		if configured := strings.TrimSpace(a.cfg.LLM.SubagentModel); configured != "" {
			return configured, a.Limits(configured)
		}
	}
	return name, limits
}

// newManager 创建主/子代理，注册工具和 subagent 入口，返回可用的 Runtime。
func (a *host) newManager(ctx context.Context) (*application.Manager, error) {
	// 目标与清单工具经应用用例读写：工具不直接碰仓储，权限和领域规则在用例里。
	manager := application.NewManagerWithRepositories(
		a.db.Sessions, a.db.Messages, a.db.Compactions, a.db.Goals, a.db.Todos, a.db.Turns, a.db.Pending,
	)
	// 工具加载期间由内核统一拒绝创建会话和启动轮次。
	manager.SetToolReadiness(a)
	// 主/子代理 的同步工具表一次注册完成，两张表故意不同（见 newToolRegistries）。
	registries, err := newToolRegistries(manager, a.skills)
	if err != nil {
		return nil, err
	}
	if err := a.registerAgent(manager, agentsession.AgentTypeMain, registries.Main, "egent terminal coding agent", a.systemPrompt); err != nil {
		return nil, err
	}
	if err := a.registerAgent(manager, agentsession.AgentTypeSub, registries.Subagent, "egent subagent", a.subagentPrompt); err != nil {
		return nil, err
	}

	// 后台加载必须放在所有同步注册之后：ToolRegistry 没有锁，协程只能在
	// 同步注册全部完成后才开始写，之后到首个轮次之前也不会再有人读它。
	a.startMCPLoad(ctx, registries.Main, registries.Subagent)
	return manager, nil
}

// startMCPLoad 在后台连接 MCP 服务器，不阻塞界面启动。
//
// 内核在两张工具表都注册完成后才允许创建会话和启动轮次。
func (a *host) startMCPLoad(
	ctx context.Context,
	mainRegistry *tool.ToolRegistry,
	subagentRegistry *tool.ToolRegistry,
) {
	if len(a.cfg.MCP.Servers) == 0 {
		return
	}
	a.mcpMu.Lock()
	a.mcpLoading = true
	a.mcpMu.Unlock()
	a.mcpDone = make(chan struct{})

	go func() {
		defer close(a.mcpDone)
		result := a.loadMCP(ctx, mainRegistry, subagentRegistry)
		a.mcpMu.Lock()
		a.mcpLoading = false
		a.mcpResult = result
		a.mcpMu.Unlock()
	}()
}

// loadMCP 连接服务器、注册工具并返回可展示的结果。
func (a *host) loadMCP(
	ctx context.Context,
	mainRegistry *tool.ToolRegistry,
	subagentRegistry *tool.ToolRegistry,
) mcp.LoadResult {
	client, err := mcp.New(ctx, a.cfg.MCP, mcp.Options{Version: a.version})
	if err != nil {
		slog.Error("mcp load failed", "error", err)
		return mcp.LoadResult{Err: err}
	}

	for _, tool := range client.Tools() {
		if err := mainRegistry.Register(tool); err != nil {
			_ = client.Close()
			return mcp.LoadResult{
				Err: fmt.Errorf("register mcp tool: %w", err),
			}
		}
		if err := subagentRegistry.Register(tool); err != nil {
			_ = client.Close()
			return mcp.LoadResult{
				Err: fmt.Errorf("register subagent mcp tool: %w", err),
			}
		}
	}

	failures := make([]string, 0, len(client.Failures()))
	for _, failure := range client.Failures() {
		failures = append(failures, fmt.Sprintf("%s（%v）", failure.Name, failure.Err))
	}
	result := mcp.LoadResult{
		ReadyServers: len(client.Servers()),
		Tools:        len(client.Tools()),
		Failures:     failures,
	}
	slog.Info(
		"mcp tools registered",
		"servers", client.Servers(),
		"tools", len(client.Tools()),
	)
	// 退出时可能已经等过加载超时，迟到的连接由加载方自己释放。
	a.mcpMu.Lock()
	if err := ctx.Err(); err != nil {
		a.mcpMu.Unlock()
		return mcp.LoadResult{Err: errors.Join(err, client.Close())}
	}
	a.mcpClient = client
	a.mcpMu.Unlock()
	return result
}

// ToolsLoading 供内核在创建会话和启动轮次前检查工具是否就绪。
func (a *host) ToolsLoading() bool {
	a.mcpMu.Lock()
	defer a.mcpMu.Unlock()
	return a.mcpLoading
}
