// Package app 装配 egent 运行所需依赖：日志、数据库、模型、提示词、技能、
// 上下文、MCP、链路追踪和 Runtime。
//
// 它被 TUI 入口和无头运行入口共用，保证两侧使用同一套装配。
package app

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

// Options 描述装配所需的、不属于配置文件的参数。
type Options struct {
	// Version 是构建版本，传给 MCP 客户端握手。
	Version string
}

// Application 保存一次运行装配出的共享依赖。
type Application struct {
	// cfg 是已加载的运行配置。
	cfg config.Config
	// version 是构建版本，传给 MCP 客户端握手。
	version string
	// logPath 是进程日志的绝对路径。
	logPath string
	// workingDirectory 是工具使用的绝对工作目录。
	workingDirectory string
	// db 是提供各实体仓储的 SQLite 数据库。
	db *database.Database
	// model 是主语言模型实现。
	model domain.LLM
	// models 是当前选中的模型、能力限制和可切换列表。
	models *modelChoice
	// systemPrompt 是主 Agent 的稳定系统指令，包含 goal 章节。
	systemPrompt string
	// subagentPrompt 是子 Agent 的系统指令，不包含 goal 章节。
	subagentPrompt string
	// runtimeContext 是宿主环境和 AGENTS.md 上下文。
	runtimeContext string
	// runtimeContexts 按工作目录缓存运行时上下文，供多目录会话复用。
	runtimeContexts map[string]string
	// runtimeContextMu 保护 runtimeContexts 的并发读写。
	runtimeContextMu sync.Mutex
	// contextConfig 是主/子 Agent 共用的上下文策略。
	contextConfig contextmgr.Config
	// summarizer 负责生成压缩摘要。
	summarizer *contextmgr.LLMSummarizer
	// middlewares 是按注册顺序应用的中间件。
	middlewares []agent.Middleware
	// skills 按工作目录解析技能目录，会话目录与启动目录可以不同。
	skills *skills.Resolver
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

// New 初始化日志、数据库、模型、提示词和观测依赖。
//
// 初始化中途失败时按已创建资源的逆序清理，避免遗留日志文件或数据库连接。
func New(
	ctx context.Context,
	cfg config.Config,
	options Options,
) (_ *Application, runErr error) {
	app := &Application{cfg: cfg, version: options.Version}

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
			runErr = errors.Join(runErr, app.Close())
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

	app.db, err = database.Open(ctx)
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
	app.systemPrompt, err = prompts.BuildSystemPrompt(prompts.SystemPromptOptions{Goals: true, Plan: true})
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
	slog.Info("skills loaded", "count", len(app.Skills().List()))
	app.runtimeContext, err = prompts.BuildRuntimeContext(prompts.RuntimeOptions{
		WorkingDirectory: app.workingDirectory,
		Shell:            "bash",
		SkillsCatalog:    app.Skills().PromptSection(),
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
	app.contextConfig = contextmgr.Config{
		Model:              startupLimits,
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
	app.summarizer = contextmgr.NewLLMSummarizer(summarizerModel, app.CurrentModel())
	return app, nil
}

// attachObservability 按配置创建链路追踪，并返回压缩摘要使用的模型。
func (a *Application) attachObservability(ctx context.Context) (domain.LLM, error) {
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

// Close 按启动的逆序关闭 MCP 连接、链路追踪、数据库和进程日志。
func (a *Application) Close() error {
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
	// subagent 表示这是子 Agent，可按配置使用独立模型。
	subagent bool
	// tools 是该 Agent 可调用的工具注册表。
	tools *domain.ToolRegistry
	// context 是该 Agent 使用的上下文管理器。
	context *contextmgr.Manager
}

// runtimeContextFor 按会话工作目录返回运行时上下文。
//
// 同一目录只构建一次并缓存：AGENTS.md、技能清单和宿主环境说明在会话
// 生命周期内保持稳定，避免每个步骤都重复读盘。技能按会话目录解析，
// 会话在启动目录之外创建时也能用上该目录的项目技能。
func (a *Application) runtimeContextFor(workingDirectory string) string {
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
		SkillsCatalog:    a.SkillsFor(workingDirectory).PromptSection(),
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
//
// 模型名和窗口按当前选择解析：每次构造只读一次快照，因此运行中切换模型
// 不影响已经开始的轮次，下一轮自然使用新值。
func (a *Application) newAgent(spec agentSpec) (*agent.ReActAgent, error) {
	modelName, modelLimits := a.agentModel(spec)
	return agent.NewReActAgent(agent.ReActConfig{
		Description:          spec.description,
		Instruction:          spec.instruction,
		RuntimeContext:       a.runtimeContext,
		RuntimeContextFor:    a.runtimeContextFor,
		ModelName:            modelName,
		ModelLimits:          modelLimits,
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
	})
}

// newAgentFactory 创建按会话工具注册表构造 Agent 的工厂。
//
// 上下文管理器按 Agent 类型共享，保留 token 估算校准；模型切换由每次构造
// Agent 时传入的模型限制体现，不重建管理器。
func (a *Application) newAgentFactory(
	spec agentSpec,
) func(tools *domain.ToolRegistry) (agent.Agent, error) {
	return func(tools *domain.ToolRegistry) (agent.Agent, error) {
		sessionSpec := spec
		sessionSpec.tools = tools
		return a.newAgent(sessionSpec)
	}
}

// agentModel 返回该 Agent 本轮使用的模型名和能力限制。
//
// 子 Agent 配置了独立模型时使用它，否则跟随主 Agent 当前选中的模型。
func (a *Application) agentModel(spec agentSpec) (string, domain.ModelLimits) {
	name, limits := a.models.snapshot()
	if spec.subagent {
		if configured := strings.TrimSpace(a.cfg.LLM.SubagentModel); configured != "" {
			return configured, a.limitsFor(configured)
		}
	}
	return name, limits
}

// Manager 创建主/子 Agent，注册工具和 subagent 入口，返回可用的 Runtime。
func (a *Application) Manager(ctx context.Context) (*runtime.Manager, error) {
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

	// skill 工具在注册表里是静态的，但会话目录在运行中可以变，所以总是注册：
	// 清单按会话目录注入，无技能时调用返回明确的失败结果。
	skillTool := skills.NewTool(a.skills)
	if err := mainToolRegistry.Register(skillTool); err != nil {
		return nil, fmt.Errorf("register skill tool: %w", err)
	}
	if err := subagentToolRegistry.Register(skillTool); err != nil {
		return nil, fmt.Errorf("register subagent skill tool: %w", err)
	}

	// goal 工具只注册给主 Agent：子 Agent 接的是被委派的单轮任务，
	// 跨轮目标属于会话级别的决定。
	goalTools, err := tools.NewGoalTools(a.db.Goals)
	if err != nil {
		return nil, fmt.Errorf("create goal tools: %w", err)
	}
	for _, tool := range goalTools {
		if err := mainToolRegistry.Register(tool); err != nil {
			return nil, fmt.Errorf("register goal tools: %w", err)
		}
	}

	// 清单也只在主 Agent：子 Agent 接的是被委派的单轮任务，界面上的"本轮计划"
	// 属于正在和人对齐的那个会话。
	todoTool, err := tools.NewTodoTool(a.db.Todos)
	if err != nil {
		return nil, fmt.Errorf("create todo tool: %w", err)
	}
	if err := mainToolRegistry.Register(todoTool); err != nil {
		return nil, fmt.Errorf("register todo tool: %w", err)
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
		subagent:    true,
		instruction: a.subagentPrompt,
		tools:       subagentToolRegistry,
		context:     subagentContextManager,
	})
	if err != nil {
		return nil, fmt.Errorf("create subagent: %w", err)
	}

	// 会话占用仓储落在 SQLite 上：多个 egent 进程共用数据库时能互相避让。
	manager := runtime.NewManagerWithRepositories(
		a.db.Sessions,
		a.db.Messages,
		a.db.Compactions,
		a.db.Leases,
		a.db.Goals,
		a.db.Todos,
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
				subagent:    true,
				instruction: a.subagentPrompt,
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
			"child reports progress and final results with the shared send_message tool. " +
			"The child session stays open after it finishes: close it with " +
			"close_subagent once you no longer need it.",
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
	if err := mainToolRegistry.Register(runtime.NewListSubagentsTool(manager)); err != nil {
		return nil, fmt.Errorf("register list_subagents tool: %w", err)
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
func (a *Application) startMCPLoad(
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
func (a *Application) loadMCP(
	ctx context.Context,
	mainRegistry *domain.ToolRegistry,
	subagentRegistry *domain.ToolRegistry,
) tui.MCPLoadResult {
	client, err := mcp.New(ctx, a.cfg.MCP, mcp.Options{Version: a.version})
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
func (a *Application) mcpFailures() []string {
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

// WorkingDirectory 返回工具使用的绝对工作目录。
func (a *Application) WorkingDirectory() string {
	return a.workingDirectory
}

// SystemPrompt 返回稳定的系统提示词。
func (a *Application) SystemPrompt() string {
	return a.systemPrompt
}

// Skills 返回启动目录下可用的技能目录。
func (a *Application) Skills() *skills.Catalog {
	return a.SkillsFor(a.workingDirectory)
}

// SkillsFor 返回该工作目录下可用的技能目录。
//
// 会话可以在启动目录之外创建，技能清单、`skill` 工具和界面的技能菜单
// 都按会话目录查询，不另存一份启动时的快照。
func (a *Application) SkillsFor(workingDirectory string) *skills.Catalog {
	return a.skills.Catalog(workingDirectory)
}

// LogPath 返回进程日志的绝对路径。
func (a *Application) LogPath() string {
	return a.logPath
}

// MCPLoading 报告 MCP 是否仍在后台连接。
func (a *Application) MCPLoading() bool {
	return a.mcpLoading
}

// MCPReady 返回后台 MCP 加载结果通道；没有配置服务器时为空。
func (a *Application) MCPReady() <-chan tui.MCPLoadResult {
	return a.mcpReady
}

// WaitMCP 等待后台 MCP 加载完成，保证轮次启动前工具集合已经确定。
func (a *Application) WaitMCP(ctx context.Context) error {
	if a.mcpReady == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case result := <-a.mcpReady:
		a.mcpReady = nil
		if result.Err != nil {
			return fmt.Errorf("load mcp: %w", result.Err)
		}
		for _, failure := range result.Failures {
			slog.Warn("mcp server unavailable", "detail", failure)
		}
		return nil
	}
}
