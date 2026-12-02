package main

import (
	"bytes"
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

// TestRunCommandVersion 验证 --version 输出构建版本号。
func TestRunCommandVersion(t *testing.T) {
	original := version
	version = "1.2.3"
	t.Cleanup(func() { version = original })

	var out bytes.Buffer
	handled, err := runCommand([]string{"--version"}, &out)
	if err != nil {
		t.Fatalf("runCommand() error = %v", err)
	}
	if !handled {
		t.Fatal("handled = false, want true")
	}
	if got := out.String(); got != "egent 1.2.3\n" {
		t.Fatalf("output = %q", got)
	}
}

// TestRunCommandHelp 验证 --help 输出用法说明。
func TestRunCommandHelp(t *testing.T) {
	var out bytes.Buffer
	handled, err := runCommand([]string{"--help"}, &out)
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	if !strings.Contains(out.String(), "config init") {
		t.Fatalf("output = %q", out.String())
	}
}

// TestRunCommandNoArgs 验证不带参数时继续启动 TUI。
func TestRunCommandNoArgs(t *testing.T) {
	var out bytes.Buffer
	handled, err := runCommand(nil, &out)
	if err != nil || handled {
		t.Fatalf("runCommand() = %v, %v, want handled=false", handled, err)
	}
}

// TestRunCommandUnknownCommand 验证未知命令返回错误。
func TestRunCommandUnknownCommand(t *testing.T) {
	var out bytes.Buffer
	handled, err := runCommand([]string{"serve"}, &out)
	if err == nil || !handled {
		t.Fatalf("runCommand() = %v, %v, want handled error", handled, err)
	}
}

// TestRunConfigInitWritesTemplate 验证 config init 在配置目录写入模板。
func TestRunConfigInitWritesTemplate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	var out bytes.Buffer
	handled, err := runCommand([]string{"config", "init"}, &out)
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	path := filepath.Join(home, ".egent", "config.json")
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("stat config error = %v", statErr)
	}
	if !strings.Contains(out.String(), path) {
		t.Fatalf("output = %q, want path %q", out.String(), path)
	}

	if _, err := runCommand([]string{"config", "init"}, &out); err == nil {
		t.Fatal("second config init error = nil, want exists error")
	}
	if _, err := runCommand([]string{"config", "init", "--force"}, &out); err != nil {
		t.Fatalf("config init --force error = %v", err)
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

// TestRegisterMCPToolsAddsServerTools 验证 MCP 配置转换后同时注册到主/子 Agent
// 的工具目录，并且模型侧工具名带服务器前缀。
func TestRegisterMCPToolsAddsServerTools(t *testing.T) {
	// 子进程直接继承本进程环境变量，不需要逐服务器配置 env。
	t.Setenv("EGENT_MAIN_MCP_HELPER", "1")

	app := &application{cfg: config.Config{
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

	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	subagentTools, err := tools.New()
	if err != nil {
		t.Fatalf("create subagent tools: %v", err)
	}

	if err := app.registerMCPTools(
		context.Background(),
		mainTools,
		subagentTools,
	); err != nil {
		t.Fatalf("register mcp tools: %v", err)
	}
	t.Cleanup(func() {
		if err := app.close(); err != nil {
			t.Fatalf("close application: %v", err)
		}
	})

	const toolName = "mcp__helper__echo"
	if !mainTools.Has(toolName) {
		t.Fatalf("main tools are missing %s", toolName)
	}
	if !subagentTools.Has(toolName) {
		t.Fatalf("subagent tools are missing %s", toolName)
	}

	tool, _ := mainTools.Lookup(toolName)
	result := mainTools.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		tool.Definition().Name,
		json.RawMessage(`{"text":"hello"}`),
	)
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", result.Content)
	}
	if result.Content != "echoed" {
		t.Fatalf("unexpected tool content: %q", result.Content)
	}

	// 成功连接的服务器进入就绪列表，没有失败项。
	if servers := app.mcpClient.Servers(); len(servers) != 1 || servers[0] != "helper" {
		t.Fatalf("unexpected ready servers: %v", servers)
	}
	if failures := app.mcpFailures(); len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
}

// TestRegisterMCPToolsListsFailedServers 验证连不上的服务器会被单独列出。
func TestRegisterMCPToolsListsFailedServers(t *testing.T) {
	app := &application{cfg: config.Config{
		MCP: config.MCP{Servers: []config.MCPServer{
			{
				Name:      "worker",
				Transport: config.MCPTransportStdio,
				Command:   "egent-command-that-does-not-exist",
			},
		}},
	}}

	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	if err := app.registerMCPTools(context.Background(), mainTools, mainTools); err != nil {
		t.Fatalf("register mcp tools: %v", err)
	}
	t.Cleanup(func() { _ = app.close() })

	if servers := app.mcpClient.Servers(); len(servers) != 0 {
		t.Fatalf("unexpected ready servers: %v", servers)
	}
	failures := app.mcpFailures()
	if len(failures) != 1 || !strings.HasPrefix(failures[0], "worker（") {
		t.Fatalf("unexpected failures: %v", failures)
	}
}

// TestRegisterMCPToolsWithoutServersIsNoop 验证未配置服务器时不注册任何工具。
func TestRegisterMCPToolsWithoutServersIsNoop(t *testing.T) {
	app := &application{}
	mainTools, err := tools.New()
	if err != nil {
		t.Fatalf("create main tools: %v", err)
	}
	before := len(mainTools.Definitions())
	if err := app.registerMCPTools(context.Background(), mainTools, mainTools); err != nil {
		t.Fatalf("register mcp tools: %v", err)
	}
	if got := len(mainTools.Definitions()); got != before {
		t.Fatalf("unexpected tool count: %d", got)
	}
}
