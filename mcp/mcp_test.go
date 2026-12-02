package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
)

// echoInput 是测试服务器 echo 工具的参数。
type echoInput struct {
	// Text 是要原样返回的文本。
	Text string `json:"text"`
}

// newTestServer 创建一个带文本、错误和图片工具的 MCP 服务器。
func newTestServer() *mcpgo.Server {
	server := mcpgo.NewServer(&mcpgo.Implementation{
		Name:    "test-server",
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
		_ context.Context,
		request *mcpgo.CallToolRequest,
	) (*mcpgo.CallToolResult, error) {
		var input echoInput
		if err := json.Unmarshal(request.Params.Arguments, &input); err != nil {
			return nil, err
		}
		return &mcpgo.CallToolResult{
			Content: []mcpgo.Content{&mcpgo.TextContent{Text: input.Text}},
		}, nil
	})

	server.AddTool(&mcpgo.Tool{
		Name:        "fail",
		Description: "Always fail.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
	}, func(
		context.Context,
		*mcpgo.CallToolRequest,
	) (*mcpgo.CallToolResult, error) {
		return &mcpgo.CallToolResult{
			Content: []mcpgo.Content{&mcpgo.TextContent{Text: "boom"}},
			IsError: true,
		}, nil
	})

	server.AddTool(&mcpgo.Tool{
		Name:        "picture",
		Description: "Return a PNG image.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		Annotations: &mcpgo.ToolAnnotations{ReadOnlyHint: true},
	}, func(
		context.Context,
		*mcpgo.CallToolRequest,
	) (*mcpgo.CallToolResult, error) {
		return &mcpgo.CallToolResult{
			Content: []mcpgo.Content{&mcpgo.ImageContent{
				MIMEType: "image/png",
				Data:     encodeTestPNG(),
			}},
		}, nil
	})

	server.AddTool(&mcpgo.Tool{
		Name:        "audio",
		Description: "Return audio content.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
	}, func(
		context.Context,
		*mcpgo.CallToolRequest,
	) (*mcpgo.CallToolResult, error) {
		return &mcpgo.CallToolResult{
			Content: []mcpgo.Content{&mcpgo.AudioContent{
				MIMEType: "audio/wav",
				Data:     []byte("fake"),
			}},
		}, nil
	})

	return server
}

// encodeTestPNG 生成一张 1×1 的 PNG 图片。
func encodeTestPNG() []byte {
	source := image.NewRGBA(image.Rect(0, 0, 1, 1))
	source.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, source); err != nil {
		panic(err)
	}
	return buffer.Bytes()
}

// connectInMemory 启动内存服务器并返回已连接的会话。
func connectInMemory(t *testing.T) *mcpgo.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcpgo.NewInMemoryTransports()
	server := newTestServer()

	go func() {
		_ = server.Run(ctx, serverTransport)
	}()

	session, err := mcpgo.NewClient(&mcpgo.Implementation{
		Name:    "test-client",
		Version: "1.0.0",
	}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("connect in-memory server: %v", err)
	}
	t.Cleanup(func() {
		_ = session.Close()
	})
	return session
}

// buildTestTools 连接内存服务器并构造领域工具。
func buildTestTools(t *testing.T, server config.MCPServer) []*tool {
	t.Helper()
	server.Name = "test"
	server.Transport = config.MCPTransportStdio
	server.Command = "unused"

	session := connectInMemory(t)
	remoteTools, err := listTools(context.Background(), session)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	tools, err := buildTools(server, session, remoteTools, 5*time.Second)
	if err != nil {
		t.Fatalf("build tools: %v", err)
	}
	return tools
}

// findTool 按模型侧名称查找测试工具。
func findTool(t *testing.T, tools []*tool, name string) *tool {
	t.Helper()
	for _, candidate := range tools {
		if candidate.Definition().Name == name {
			return candidate
		}
	}
	t.Fatalf("tool %q is missing from %v", name, toolNames(tools))
	return nil
}

// toolNames 返回工具名称列表，便于失败信息定位。
func toolNames(tools []*tool) []string {
	names := make([]string, 0, len(tools))
	for _, candidate := range tools {
		names = append(names, candidate.Definition().Name)
	}
	return names
}

// TestBuildToolsUsesPrefixedNames 验证工具名带服务器前缀并保留 schema。
func TestBuildToolsUsesPrefixedNames(t *testing.T) {
	tools := buildTestTools(t, config.MCPServer{})
	echo := findTool(t, tools, "mcp__test__echo")
	if echo.remoteName != "echo" {
		t.Fatalf("unexpected remote name: %s", echo.remoteName)
	}
	if echo.definition.Description != "Echo the given text." {
		t.Fatalf("unexpected description: %s", echo.definition.Description)
	}
	if !strings.Contains(string(echo.definition.InputSchema), `"required":["text"]`) {
		t.Fatalf("input schema was not preserved: %s", echo.definition.InputSchema)
	}
}

// TestExecuteMapsTextResult 验证文本结果原样返回。
func TestExecuteMapsTextResult(t *testing.T) {
	tools := buildTestTools(t, config.MCPServer{})
	echo := findTool(t, tools, "mcp__test__echo")

	result := echo.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"text":"hello"}`),
	)
	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	if result.Content != "hello" {
		t.Fatalf("unexpected content: %q", result.Content)
	}
}

// TestExecutePropagatesToolError 验证服务器报告的错误保留为失败结果。
func TestExecutePropagatesToolError(t *testing.T) {
	tools := buildTestTools(t, config.MCPServer{})
	fail := findTool(t, tools, "mcp__test__fail")

	result := fail.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{}`),
	)
	if !result.IsError {
		t.Fatalf("expected error result")
	}
	if result.Content != "boom" {
		t.Fatalf("unexpected content: %q", result.Content)
	}
}

// TestExecuteAttachesImagePart 验证图片内容转换为图片分段。
func TestExecuteAttachesImagePart(t *testing.T) {
	tools := buildTestTools(t, config.MCPServer{})
	picture := findTool(t, tools, "mcp__test__picture")

	result := picture.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{}`),
	)
	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	if len(result.ContentParts) != 1 {
		t.Fatalf("expected one content part, got %d", len(result.ContentParts))
	}
	part, ok := result.ContentParts[0].(domain.ImagePart)
	if !ok {
		t.Fatalf("unexpected content part type: %T", result.ContentParts[0])
	}
	if !strings.HasPrefix(part.URL, "data:image/") {
		t.Fatalf("unexpected image part URL: %s", part.URL)
	}
}

// TestExecuteDegradesUnsupportedContent 验证不支持的内容类型降级为文本说明。
func TestExecuteDegradesUnsupportedContent(t *testing.T) {
	tools := buildTestTools(t, config.MCPServer{})
	audio := findTool(t, tools, "mcp__test__audio")

	result := audio.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{}`),
	)
	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	if !strings.Contains(result.Content, "audio content omitted") {
		t.Fatalf("unexpected content: %q", result.Content)
	}
	if len(result.ContentParts) != 0 {
		t.Fatalf("audio must not produce content parts")
	}
}

// TestBuildToolsHonorsFilters 验证 enabled_tools 与 disabled_tools 过滤。
func TestBuildToolsHonorsFilters(t *testing.T) {
	tools := buildTestTools(t, config.MCPServer{EnabledTools: []string{"echo", "fail"}})
	if strings.Join(toolNames(tools), ",") != "mcp__test__echo,mcp__test__fail" {
		t.Fatalf("unexpected tools: %v", toolNames(tools))
	}

	tools = buildTestTools(t, config.MCPServer{DisabledTools: []string{"echo"}})
	for _, name := range toolNames(tools) {
		if name == "mcp__test__echo" {
			t.Fatalf("disabled tool is still exposed")
		}
	}
}

// TestConcurrencySafetyFollowsAnnotations 验证只读注解决定并发声明。
func TestConcurrencySafetyFollowsAnnotations(t *testing.T) {
	tools := buildTestTools(t, config.MCPServer{})
	if findTool(t, tools, "mcp__test__echo").IsConcurrencySafe(nil) {
		t.Fatalf("unannotated tool must be exclusive")
	}
	if !findTool(t, tools, "mcp__test__picture").IsConcurrencySafe(nil) {
		t.Fatalf("read-only tool should be concurrency safe")
	}
}

// TestPublicToolNameSanitizesAndHashes 验证非法字符清理和超长名称哈希。
func TestPublicToolNameSanitizesAndHashes(t *testing.T) {
	if got := publicToolName("github", "create_issue"); got != "mcp__github__create_issue" {
		t.Fatalf("unexpected name: %s", got)
	}

	sanitized := publicToolName("my server", "read.file")
	if strings.ContainsAny(sanitized, " .") {
		t.Fatalf("name was not sanitized: %s", sanitized)
	}

	long := strings.Repeat("x", 200)
	firstName := publicToolName("server", long)
	secondName := publicToolName("server", long)
	if firstName != secondName {
		t.Fatalf("hash suffix is not stable: %s != %s", firstName, secondName)
	}
	if len(firstName) > maxToolNameLength {
		t.Fatalf("name is too long: %d", len(firstName))
	}
	if other := publicToolName("other", long); other == firstName {
		t.Fatalf("different servers must not collide: %s", other)
	}
}

// TestNewSkipsUnreachableServer 验证连不上的服务器只跳过其工具，不阻断启动。
func TestNewSkipsUnreachableServer(t *testing.T) {
	client, err := New(context.Background(), config.MCP{Servers: []config.MCPServer{{
		Name:      "missing",
		Transport: config.MCPTransportStdio,
		Command:   "egent-command-that-does-not-exist",
	}}}, Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer client.Close()
	if got := len(client.Tools()); got != 0 {
		t.Fatalf("unexpected tools: %d", got)
	}
}

// TestNewRejectsInvalidServer 验证配置非法时直接报错，而不是静默跳过。
func TestNewRejectsInvalidServer(t *testing.T) {
	_, err := New(context.Background(), config.MCP{Servers: []config.MCPServer{{
		Name:      "broken",
		Transport: config.MCPTransportHTTP,
	}}}, Options{})
	if err == nil {
		t.Fatalf("expected error")
	}
	if !strings.Contains(err.Error(), "broken") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestHelperProcess 在子进程中充当 MCP 服务器。
func TestHelperProcess(t *testing.T) {
	if os.Getenv("EGENT_MCP_HELPER") != "1" {
		return
	}
	if err := newTestServer().Run(context.Background(), &mcpgo.StdioTransport{}); err != nil {
		t.Fatalf("run helper server: %v", err)
	}
}

// TestSilentHelperProcess 在子进程中只读 stdin 到 EOF 后退出，模拟一个能启动
// 但从不响应 initialize 的服务器。
func TestSilentHelperProcess(t *testing.T) {
	if os.Getenv("EGENT_MCP_SILENT_HELPER") != "1" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// TestNewReturnsAfterStartupTimeout 验证握手超时时立即返回，不等 goroutine 收尾。
func TestNewReturnsAfterStartupTimeout(t *testing.T) {
	t.Setenv("EGENT_MCP_SILENT_HELPER", "1")

	started := time.Now()
	client, err := New(context.Background(), config.MCP{
		StartupTimeout: config.Duration(300 * time.Millisecond),
		ToolTimeout:    config.Duration(time.Second),
		Servers: []config.MCPServer{{
			Name:      "silent",
			Transport: config.MCPTransportStdio,
			Command:   os.Args[0],
			Args:      []string{"-test.run=TestSilentHelperProcess"},
		}},
	}, Options{})
	elapsed := time.Since(started)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer client.Close()
	if got := len(client.Tools()); got != 0 {
		t.Fatalf("unexpected tools: %d", got)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("startup timeout did not return promptly: %s", elapsed)
	}
}

// TestNewConnectsStdioServer 验证通过 stdio 子进程完成连接、调用和关闭。
func TestNewConnectsStdioServer(t *testing.T) {
	// 子进程直接继承本进程环境变量，不需要逐服务器配置 env。
	t.Setenv("EGENT_MCP_HELPER", "1")

	client, err := New(context.Background(), config.MCP{
		StartupTimeout: config.Duration(30 * time.Second),
		ToolTimeout:    config.Duration(10 * time.Second),
		Servers: []config.MCPServer{{
			Name:      "helper",
			Transport: config.MCPTransportStdio,
			Command:   os.Args[0],
			Args:      []string{"-test.run=TestHelperProcess"},
		}},
	}, Options{Version: "test"})
	if err != nil {
		t.Fatalf("connect helper server: %v", err)
	}

	tools := client.Tools()
	if len(tools) != 4 {
		t.Fatalf("unexpected tools: %d", len(tools))
	}
	var echo domain.Tool
	for _, candidate := range tools {
		if candidate.Definition().Name == "mcp__helper__echo" {
			echo = candidate
		}
	}
	if echo == nil {
		t.Fatalf("echo tool is missing")
	}
	result := echo.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"text":"stdio works"}`),
	)
	if result.IsError || result.Content != "stdio works" {
		t.Fatalf("unexpected result: %+v", result)
	}

	if err := client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	if got := len(client.Tools()); got != 0 {
		t.Fatalf("tools must be released after close: %d", got)
	}
}

// TestHeaderRoundTripperAppliesHeaders 验证请求头包装器写入配置的请求头。
func TestHeaderRoundTripperAppliesHeaders(t *testing.T) {
	var seen string
	transport := headerRoundTripper{
		base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			seen = request.Header.Get("Authorization")
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		}),
		headers: map[string]string{"Authorization": "Bearer token"},
	}
	request, err := http.NewRequest(http.MethodGet, "http://example.invalid", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	_ = response.Body.Close()
	if seen != "Bearer token" {
		t.Fatalf("unexpected header: %q", seen)
	}
	if request.Header.Get("Authorization") != "" {
		t.Fatalf("original request must not be mutated")
	}
}

// roundTripFunc 把函数适配为 http.RoundTripper。
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip 调用被包装的函数。
func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

// TestNewRecordsFailure 验证连不上的服务器进入失败清单，不阻断启动。
func TestNewRecordsFailure(t *testing.T) {
	client, err := New(context.Background(), config.MCP{Servers: []config.MCPServer{{
		Name:      "missing",
		Transport: config.MCPTransportStdio,
		Command:   "egent-command-that-does-not-exist",
	}}}, Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer client.Close()

	if got := len(client.Tools()); got != 0 {
		t.Fatalf("unexpected tools: %d", got)
	}
	failures := client.Failures()
	if len(failures) != 1 {
		t.Fatalf("failures = %d, want 1", len(failures))
	}
	if failures[0].Name != "missing" {
		t.Fatalf("unexpected name: %s", failures[0].Name)
	}
	if failures[0].Err == nil {
		t.Fatalf("failed server must carry a reason")
	}
}

// TestNewReportsReadyServers 验证成功连接的服务器与工具数量可被统计。
func TestNewReportsReadyServers(t *testing.T) {
	t.Setenv("EGENT_MCP_HELPER", "1")

	client, err := New(context.Background(), config.MCP{
		StartupTimeout: config.Duration(30 * time.Second),
		ToolTimeout:    config.Duration(10 * time.Second),
		Servers: []config.MCPServer{
			{
				Name:      "helper",
				Transport: config.MCPTransportStdio,
				Command:   os.Args[0],
				Args:      []string{"-test.run=TestHelperProcess"},
			},
			{
				Name:      "missing",
				Transport: config.MCPTransportStdio,
				Command:   "egent-command-that-does-not-exist",
			},
		},
	}, Options{})
	if err != nil {
		t.Fatalf("connect servers: %v", err)
	}
	defer client.Close()

	if servers := client.Servers(); len(servers) != 1 || servers[0] != "helper" {
		t.Fatalf("unexpected ready servers: %v", servers)
	}
	if len(client.Tools()) == 0 {
		t.Fatalf("expected tools from the helper server")
	}
	if failures := client.Failures(); len(failures) != 1 || failures[0].Name != "missing" {
		t.Fatalf("unexpected failures: %v", failures)
	}
}
