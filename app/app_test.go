package app

import (
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/skills"
	"github.com/jiawei666/egent/tools"
)

// TestSetupProcessLogWritesStandardAndStructuredLogs 验证标准日志和 slog
// 都会追加写入可自动创建父目录的日志文件。
func TestSetupProcessLogWritesStandardAndStructuredLogs(t *testing.T) {
	originalLogOutput := log.Writer()
	originalLogFlags := log.Flags()
	originalLogger := slog.Default()
	t.Cleanup(func() {
		log.SetOutput(originalLogOutput)
		log.SetFlags(originalLogFlags)
		slog.SetDefault(originalLogger)
	})

	path := filepath.Join(t.TempDir(), "nested", "egent.log")
	closeLog, err := setupProcessLog(path)
	if err != nil {
		t.Fatalf("setupProcessLog() error = %v", err)
	}
	log.Print("standard logger entry")
	slog.Info("structured logger entry", "session_id", "session-test")
	if err := closeLog(); err != nil {
		t.Fatalf("close log error = %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log error = %v", err)
	}
	text := string(content)
	for _, expected := range []string{
		"standard logger entry",
		"structured logger entry",
		"session_id=session-test",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("log content = %q, want %q", text, expected)
		}
	}
}

// TestMCPHelperProcess 在子进程中充当 MCP 服务器，供装配测试使用。
func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("EGENT_MAIN_MCP_HELPER") != "1" {
		return
	}
	server := mcpgo.NewServer(&mcpgo.Implementation{
		Name:    "helper",
		Version: "1.0.0",
	}, nil)
	server.AddTool(&mcpgo.Tool{
		Name:        "echo",
		Description: "Echo the given text.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{"text":{"type":"string"}},
			"required":["text"]
		}`),
	}, func(
		context.Context,
		*mcpgo.CallToolRequest,
	) (*mcpgo.CallToolResult, error) {
		return &mcpgo.CallToolResult{
			Content: []mcpgo.Content{&mcpgo.TextContent{Text: "echoed"}},
		}, nil
	})
	if err := server.Run(context.Background(), &mcpgo.StdioTransport{}); err != nil {
		t.Fatalf("run helper server: %v", err)
	}
}

// TestLoadMCPRegistersTools 验证 MCP 工具同时注册到主/子 Agent 的工具目录，
// 并且模型侧工具名带服务器前缀。
func TestLoadMCPRegistersTools(t *testing.T) {
	// 子进程直接继承本进程环境变量，不需要逐服务器配置 env。
	t.Setenv("EGENT_MAIN_MCP_HELPER", "1")

	app := &Application{cfg: config.Config{
		MCP: config.MCP{
			StartupTimeout: config.Duration(60 * time.Second),
			ToolTimeout:    config.Duration(10 * time.Second),
			Servers: []config.MCPServer{{
				Name:      "helper",
				Transport: config.MCPTransportStdio,
				Command:   os.Args[0],
				Args:      []string{"-test.run=TestMCPHelperProcess"},
			}},
		},
	}}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Fatalf("close application: %v", err)
		}
	})

	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	subagentTools, err := tools.New()
	if err != nil {
		t.Fatalf("create subagent tools: %v", err)
	}

	result := app.loadMCP(context.Background(), mainTools, subagentTools)
	if result.Err != nil {
		t.Fatalf("load mcp: %v", result.Err)
	}
	if result.ReadyServers != 1 || result.Tools != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(result.Failures) != 0 {
		t.Fatalf("unexpected failures: %v", result.Failures)
	}

	const toolName = "mcp__helper__echo"
	if !mainTools.Has(toolName) {
		t.Fatalf("main tools are missing %s", toolName)
	}
	if !subagentTools.Has(toolName) {
		t.Fatalf("subagent tools are missing %s", toolName)
	}

	tool, _ := mainTools.Lookup(toolName)
	executed := mainTools.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		tool.Definition().Name,
		json.RawMessage(`{"text":"hello"}`),
	)
	if executed.IsError {
		t.Fatalf("unexpected tool error: %s", executed.Content)
	}
	if executed.Content != "echoed" {
		t.Fatalf("unexpected tool content: %q", executed.Content)
	}
}

// TestLoadMCPReportsFailures 验证连不上的服务器会被单独列出。
func TestLoadMCPReportsFailures(t *testing.T) {
	app := &Application{cfg: config.Config{
		MCP: config.MCP{Servers: []config.MCPServer{
			{
				Name:      "worker",
				Transport: config.MCPTransportStdio,
				Command:   "egent-command-that-does-not-exist",
			},
		}},
	}}
	t.Cleanup(func() { _ = app.Close() })

	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	result := app.loadMCP(context.Background(), mainTools, mainTools)
	if result.Err != nil {
		t.Fatalf("load mcp: %v", result.Err)
	}
	if result.ReadyServers != 0 || result.Tools != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(result.Failures) != 1 || !strings.HasPrefix(result.Failures[0], "worker（") {
		t.Fatalf("unexpected failures: %v", result.Failures)
	}
}

// TestStartMCPLoadPublishesResult 验证后台加载会投递结果并关闭完成信号。
func TestStartMCPLoadPublishesResult(t *testing.T) {
	t.Setenv("EGENT_MAIN_MCP_HELPER", "1")

	app := &Application{cfg: config.Config{
		MCP: config.MCP{
			StartupTimeout: config.Duration(60 * time.Second),
			Servers: []config.MCPServer{{
				Name:      "helper",
				Transport: config.MCPTransportStdio,
				Command:   os.Args[0],
				Args:      []string{"-test.run=TestMCPHelperProcess"},
			}},
		},
	}}
	t.Cleanup(func() { _ = app.Close() })

	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	subagentTools, err := tools.New()
	if err != nil {
		t.Fatalf("create subagent tools: %v", err)
	}

	app.startMCPLoad(context.Background(), mainTools, subagentTools)
	if !app.mcpLoading {
		t.Fatalf("mcp loading flag must be set while loading")
	}
	if app.mcpReady == nil || app.mcpDone == nil {
		t.Fatalf("mcp channels must be initialised")
	}

	select {
	case result := <-app.mcpReady:
		if result.Err != nil {
			t.Fatalf("load mcp: %v", result.Err)
		}
		if result.ReadyServers != 1 || result.Tools != 1 {
			t.Fatalf("unexpected result: %+v", result)
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("mcp load did not publish a result")
	}

	select {
	case <-app.mcpDone:
	case <-time.After(10 * time.Second):
		t.Fatalf("mcp load did not finish")
	}
	if !mainTools.Has("mcp__helper__echo") {
		t.Fatalf("tools were not registered before mcpDone closed")
	}
}

// TestStartMCPLoadWithoutServersIsNoop 验证未配置服务器时不启动后台加载。
func TestStartMCPLoadWithoutServersIsNoop(t *testing.T) {
	app := &Application{}
	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	before := len(mainTools.Definitions())
	app.startMCPLoad(context.Background(), mainTools, mainTools)

	if app.mcpLoading || app.mcpReady != nil || app.mcpDone != nil {
		t.Fatalf("mcp load must not start without servers")
	}
	if got := len(mainTools.Definitions()); got != before {
		t.Fatalf("unexpected tool count: %d", got)
	}
}

// TestStartMCPLoadDoesNotBlock 验证后台加载立即返回，界面不必等服务器连上。
func TestStartMCPLoadDoesNotBlock(t *testing.T) {
	app := &Application{cfg: config.Config{
		MCP: config.MCP{
			StartupTimeout: config.Duration(time.Second),
			Servers: []config.MCPServer{{
				Name:      "stuck",
				Transport: config.MCPTransportStdio,
				Command:   "sh",
				Args:      []string{"-c", "sleep 5"},
			}},
		},
	}}
	t.Cleanup(func() { _ = app.Close() })

	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	subagentTools, err := tools.New()
	if err != nil {
		t.Fatalf("create subagent tools: %v", err)
	}

	started := time.Now()
	app.startMCPLoad(context.Background(), mainTools, subagentTools)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("startMCPLoad blocked for %s", elapsed)
	}
	if !app.mcpLoading {
		t.Fatalf("mcp loading flag must be set")
	}

	select {
	case result := <-app.mcpReady:
		if result.Err != nil {
			t.Fatalf("load mcp: %v", result.Err)
		}
		if result.ReadyServers != 0 || result.Tools != 0 {
			t.Fatalf("unexpected result: %+v", result)
		}
		if len(result.Failures) != 1 || !strings.HasPrefix(result.Failures[0], "stuck（") {
			t.Fatalf("unexpected failures: %v", result.Failures)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("mcp load did not publish a result")
	}
}

// TestRuntimeContextForCachesPerDirectory 验证运行时上下文按工作目录缓存，
// 并且不注入会话时间戳。
//
// 模型请求的缓存命中依赖前缀逐字节一致：运行时上下文里只保留宿主环境、
// 技能清单和 AGENTS.md，避免时间戳这类每进程必变的字段破坏前缀。
func TestRuntimeContextForCachesPerDirectory(t *testing.T) {
	t.Parallel()

	workingDirectory := t.TempDir()
	application := &Application{
		workingDirectory: workingDirectory,
		runtimeContexts:  make(map[string]string),
	}

	first := application.runtimeContextFor(workingDirectory)
	if first == "" {
		t.Fatal("runtime context is empty")
	}
	if strings.Contains(first, "Session started at") {
		t.Fatalf("runtime context must not embed a session timestamp: %q", first)
	}
	if cached := application.runtimeContextFor(workingDirectory); cached != first {
		t.Fatalf("cached runtime context = %q, want %q", cached, first)
	}
	if len(application.runtimeContexts) != 1 {
		t.Fatalf("runtime context cache size = %d, want 1",
			len(application.runtimeContexts))
	}
}

// TestRuntimeContextForFollowsSessionDirectory 验证会话在启动目录之外创建时，
// 技能清单和 AGENTS.md 都按会话目录解析，而不是固定在启动目录。
func TestRuntimeContextForFollowsSessionDirectory(t *testing.T) {
	t.Parallel()

	startDirectory := t.TempDir()
	sessionDirectory := t.TempDir()
	writeTestFile(t, filepath.Join(
		startDirectory, ".agents", "skills", "start-release", "SKILL.md",
	), `---
name: start-release
description: Publish from the start directory.
---

Start steps.
`)
	writeTestFile(t, filepath.Join(
		sessionDirectory, ".agents", "skills", "session-debug", "SKILL.md",
	), `---
name: session-debug
description: Debug from the session directory.
---

Session steps.
`)
	writeTestFile(t, filepath.Join(sessionDirectory, "AGENTS.md"), "会话目录的项目说明。\n")

	application := &Application{
		workingDirectory: startDirectory,
		runtimeContexts:  make(map[string]string),
		skills: skills.NewResolver(skills.Options{
			WorkingDirectory: startDirectory,
			HomeDirectory:    t.TempDir(),
		}),
	}

	startContext := application.runtimeContextFor(startDirectory)
	if !strings.Contains(startContext, "start-release") {
		t.Fatalf("start context is missing the start directory skill:\n%s", startContext)
	}
	if strings.Contains(startContext, "session-debug") {
		t.Fatalf("start context leaked the session directory skill:\n%s", startContext)
	}

	sessionContext := application.runtimeContextFor(sessionDirectory)
	if !strings.Contains(sessionContext, "session-debug") {
		t.Fatalf("session context is missing the session directory skill:\n%s", sessionContext)
	}
	if strings.Contains(sessionContext, "start-release") {
		t.Fatalf("session context leaked the start directory skill:\n%s", sessionContext)
	}
	if !strings.Contains(sessionContext, filepath.Join(sessionDirectory, "AGENTS.md")) {
		t.Fatalf("session context is missing the session AGENTS.md path:\n%s", sessionContext)
	}
}

// writeTestFile 创建父目录并写入内容。
func writeTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create directory for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
