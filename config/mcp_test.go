package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeMCPConfig 在临时目录写入 mcp.json 并把路径指向它。
func writeMCPConfig(t *testing.T, content string) string {
	t.Helper()
	directory := t.TempDir()
	path := filepath.Join(directory, MCPFileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write mcp config: %v", err)
	}
	t.Setenv("EGENT_MCP_CONFIG", path)
	return path
}

// TestLoadMCPConfigInfersStdioTransport 验证 stdio 传输由 command 推断。
func TestLoadMCPConfigInfersStdioTransport(t *testing.T) {
	writeMCPConfig(t, `{
	  "servers": {
	    "files": {
	      "command": "npx",
	      "args": ["-y", "@modelcontextprotocol/server-filesystem", "."],
	      "cwd": "/tmp"
	    }
	  }
	}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if len(loaded.Servers) != 1 {
		t.Fatalf("unexpected servers: %d", len(loaded.Servers))
	}
	server := loaded.Servers[0]
	if server.Name != "files" {
		t.Fatalf("unexpected name: %s", server.Name)
	}
	if server.Transport != MCPTransportStdio {
		t.Fatalf("unexpected transport: %s", server.Transport)
	}
	if len(server.Args) != 3 {
		t.Fatalf("unexpected args: %v", server.Args)
	}
}

// TestLoadMCPConfigGlobalTimeouts 验证超时只有全局配置，缺省时取默认值。
func TestLoadMCPConfigGlobalTimeouts(t *testing.T) {
	writeMCPConfig(t, `{"servers":{"off":{"command":"server"}}}`)
	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if loaded.StartupTimeout != defaultMCPStartupTimeout {
		t.Fatalf("unexpected startup timeout: %s", loaded.StartupTimeout)
	}
	if loaded.ToolTimeout != defaultMCPToolTimeout {
		t.Fatalf("unexpected tool timeout: %s", loaded.ToolTimeout)
	}

	writeMCPConfig(t, `{
	  "startup_timeout_seconds": 45,
	  "tool_timeout_seconds": 0,
	  "servers": {"off": {"command": "server"}}
	}`)
	loaded, err = loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if loaded.StartupTimeout != Duration(45*time.Second) {
		t.Fatalf("unexpected startup timeout: %s", loaded.StartupTimeout)
	}
	if loaded.ToolTimeout != 0 {
		t.Fatalf("tool timeout must allow disabling: %s", loaded.ToolTimeout)
	}
}

// TestLoadMCPConfigExpandsHeaderPlaceholders 验证请求头中的 {{VAR}} 展开。
func TestLoadMCPConfigExpandsHeaderPlaceholders(t *testing.T) {
	t.Setenv("EGENT_MCP_TEST_TOKEN", "secret-token")
	writeMCPConfig(t, `{
	  "servers": {
	    "remote": {
	      "url": "https://example.com/mcp",
	      "headers": {
	        "Authorization": "Bearer {{EGENT_MCP_TEST_TOKEN}}",
	        "X-Static": "static",
	        "X-Absent": "{{EGENT_MCP_TEST_MISSING}}"
	      },
	      "enabled_tools": ["search"]
	    }
	  }
	}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if len(loaded.Servers) != 1 {
		t.Fatalf("unexpected servers: %d", len(loaded.Servers))
	}
	server := loaded.Servers[0]
	if server.Transport != MCPTransportHTTP {
		t.Fatalf("unexpected transport: %s", server.Transport)
	}
	if server.Headers["Authorization"] != "Bearer secret-token" {
		t.Fatalf("unexpected authorization header: %q", server.Headers["Authorization"])
	}
	if server.Headers["X-Static"] != "static" {
		t.Fatalf("unexpected static header: %v", server.Headers)
	}
	if _, exists := server.Headers["X-Absent"]; exists {
		t.Fatalf("header with missing variable must be dropped: %v", server.Headers)
	}
	if strings.Join(server.EnabledTools, ",") != "search" {
		t.Fatalf("unexpected enabled tools: %v", server.EnabledTools)
	}
}

// TestLoadMCPConfigExpandsParameterPlaceholders 验证命令、参数、目录和端点都能
// 引用环境变量。
func TestLoadMCPConfigExpandsParameterPlaceholders(t *testing.T) {
	t.Setenv("EGENT_MCP_TEST_BIN", "npx")
	t.Setenv("EGENT_MCP_TEST_TOKEN", "secret-token")
	t.Setenv("EGENT_MCP_TEST_HOME", t.TempDir())
	writeMCPConfig(t, `{
	  "servers": {
	    "stdio": {
	      "command": "{{EGENT_MCP_TEST_BIN}}",
	      "args": ["-y", "server", "--token", "{{EGENT_MCP_TEST_TOKEN}}"],
	      "cwd": "{{EGENT_MCP_TEST_HOME}}/work"
	    },
	    "http": {
	      "url": "https://example.com/{{EGENT_MCP_TEST_TOKEN}}"
	    }
	  }
	}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if len(loaded.Servers) != 2 {
		t.Fatalf("unexpected servers: %d", len(loaded.Servers))
	}
	byName := make(map[string]MCPServer, len(loaded.Servers))
	for _, server := range loaded.Servers {
		byName[server.Name] = server
	}
	stdio, ok := byName["stdio"]
	if !ok {
		t.Fatalf("stdio server is missing: %v", loaded.Servers)
	}
	if stdio.Command != "npx" {
		t.Fatalf("unexpected command: %q", stdio.Command)
	}
	if strings.Join(stdio.Args, " ") != "-y server --token secret-token" {
		t.Fatalf("unexpected args: %v", stdio.Args)
	}
	if !strings.HasSuffix(stdio.Cwd, string(filepath.Separator)+"work") {
		t.Fatalf("unexpected cwd: %q", stdio.Cwd)
	}
	httpServer, ok := byName["http"]
	if !ok {
		t.Fatalf("http server is missing: %v", loaded.Servers)
	}
	if httpServer.URL != "https://example.com/secret-token" {
		t.Fatalf("unexpected url: %q", httpServer.URL)
	}
}

// TestLoadMCPConfigExpandsMultiplePlaceholders 验证同一个值里的多个引用都会展开，
// 且展开结果不会被二次解析。
func TestLoadMCPConfigExpandsMultiplePlaceholders(t *testing.T) {
	t.Setenv("EGENT_MCP_TEST_A", "alpha")
	t.Setenv("EGENT_MCP_TEST_B", "beta")
	writeMCPConfig(t, `{
	  "servers": {
	    "multi": {
	      "command": "{{EGENT_MCP_TEST_A}}",
	      "args": ["{{EGENT_MCP_TEST_A}}-{{EGENT_MCP_TEST_B}}", "{{EGENT_MCP_TEST_B}}"],
	      "headers": {"X-Joined": "{{EGENT_MCP_TEST_A}}/{{EGENT_MCP_TEST_B}}"}
	    }
	  }
	}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	server := loaded.Servers[0]
	if server.Command != "alpha" {
		t.Fatalf("unexpected command: %q", server.Command)
	}
	if strings.Join(server.Args, ",") != "alpha-beta,beta" {
		t.Fatalf("unexpected args: %v", server.Args)
	}
	if server.Headers["X-Joined"] != "alpha/beta" {
		t.Fatalf("unexpected header: %q", server.Headers["X-Joined"])
	}
}

// TestLoadMCPConfigDoesNotExpandTwice 验证变量值里的花括号不会被二次展开。
func TestLoadMCPConfigDoesNotExpandTwice(t *testing.T) {
	t.Setenv("EGENT_MCP_TEST_A", "{{EGENT_MCP_TEST_B}}")
	writeMCPConfig(t, `{"servers":{"nested":{"command":"{{EGENT_MCP_TEST_A}}"}}}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if got := loaded.Servers[0].Command; got != "{{EGENT_MCP_TEST_B}}" {
		t.Fatalf("unexpected command: %q", got)
	}
}

// TestLoadMCPConfigSkipsDisabledServer 验证 enabled=false 的服务器被跳过。
func TestLoadMCPConfigSkipsDisabledServer(t *testing.T) {
	writeMCPConfig(t, `{
	  "servers": {
	    "off": {"command": "server", "enabled": false}
	  }
	}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if len(loaded.Servers) != 0 {
		t.Fatalf("disabled server was loaded: %+v", loaded.Servers)
	}
}

// TestLoadMCPConfigRejectsInvalidConfig 验证非法配置直接报错。
func TestLoadMCPConfigRejectsInvalidConfig(t *testing.T) {
	cases := map[string]string{
		"both command and url":   `{"servers":{"bad":{"command":"server","url":"https://example.com"}}}`,
		"missing endpoint":       `{"servers":{"bad":{}}}`,
		"invalid name":           `{"servers":{"bad name":{"command":"server"}}}`,
		"unknown field":          `{"servers":{"bad":{"command":"server","bogus":true}}}`,
		"unknown transport":      `{"servers":{"bad":{"transport":"sse","command":"server"}}}`,
		"server level timeout":   `{"servers":{"bad":{"command":"server","tool_timeout_seconds":5}}}`,
		"negative startup":       `{"startup_timeout_seconds":-1,"servers":{}}`,
		"zero startup":           `{"startup_timeout_seconds":0,"servers":{}}`,
		"negative tool":          `{"tool_timeout_seconds":-1,"servers":{}}`,
		"unclosed placeholder":   `{"servers":{"bad":{"url":"https://x","headers":{"A":"{{TOKEN"}}}}}`,
		"invalid placeholder":    `{"servers":{"bad":{"url":"https://x","headers":{"A":"{{1TOKEN}}"}}}}`,
		"unset command variable": `{"servers":{"bad":{"command":"{{EGENT_MCP_TEST_MISSING}}"}}}`,
		"unset arg variable":     `{"servers":{"bad":{"command":"server","args":["{{EGENT_MCP_TEST_MISSING}}"]}}}`,
		"unset url variable":     `{"servers":{"bad":{"url":"https://x/{{EGENT_MCP_TEST_MISSING}}"}}}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			writeMCPConfig(t, content)
			if _, err := loadMCPConfig(t.TempDir()); err == nil {
				t.Fatalf("expected error")
			}
		})
	}
}

// TestLoadMCPConfigMissingFile 验证没有配置文件时不启用任何服务器。
func TestLoadMCPConfigMissingFile(t *testing.T) {
	t.Setenv("EGENT_MCP_CONFIG", filepath.Join(t.TempDir(), "absent.json"))

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if len(loaded.Servers) != 0 {
		t.Fatalf("unexpected servers: %+v", loaded.Servers)
	}
}

// TestLoadMCPConfigSortsServers 验证服务器按名称排序，保证工具顺序稳定。
func TestLoadMCPConfigSortsServers(t *testing.T) {
	writeMCPConfig(t, `{
	  "servers": {
	    "zeta": {"command": "zeta-server"},
	    "alpha": {"command": "alpha-server"}
	  }
	}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if len(loaded.Servers) != 2 {
		t.Fatalf("unexpected servers: %d", len(loaded.Servers))
	}
	if loaded.Servers[0].Name != "alpha" || loaded.Servers[1].Name != "zeta" {
		t.Fatalf("unexpected order: %v", loaded.Servers)
	}
}

// TestDurationMarshalsSeconds 验证时长在 JSON 中按秒数往返。
func TestDurationMarshalsSeconds(t *testing.T) {
	writeMCPConfig(t, `{"startup_timeout_seconds": 12.5, "servers": {"off": {"command": "server"}}}`)

	loaded, err := loadMCPConfig(t.TempDir())
	if err != nil {
		t.Fatalf("load mcp config: %v", err)
	}
	if loaded.StartupTimeout != Duration(12500*time.Millisecond) {
		t.Fatalf("unexpected startup timeout: %s", loaded.StartupTimeout)
	}
}
