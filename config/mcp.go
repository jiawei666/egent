package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// MCPFileName 是 MCP 服务器配置的文件名。
const MCPFileName = "mcp.json"

const (
	// defaultMCPStartupTimeout 是等待服务器完成握手和工具发现的最长时间。
	defaultMCPStartupTimeout = Duration(30 * time.Second)
	// defaultMCPToolTimeout 是单次 MCP 工具调用的最长等待时间。
	defaultMCPToolTimeout = Duration(60 * time.Second)
)

// mcpServerNamePattern 是 MCP 服务器名称必须满足的形式。
//
// 名称会进入模型侧工具名，限制字符集和长度可以为工具名预留前缀空间。
var mcpServerNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// mcpEnvPlaceholder 匹配请求头值中的 {{VAR}} 环境变量引用。
var mcpEnvPlaceholder = regexp.MustCompile(`\{\{([A-Za-z_][A-Za-z0-9_]*)\}\}`)

// Duration 是 JSON 中以秒为单位表示的时长。
type Duration time.Duration

// MarshalJSON 把时长序列化为秒数。
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).Seconds())
}

// String 以 Go 时长格式输出，便于日志和错误信息。
func (d Duration) String() string {
	return time.Duration(d).String()
}

// UnmarshalJSON 从秒数解析时长，null 按零值处理。
func (d *Duration) UnmarshalJSON(data []byte) error {
	var seconds *float64
	if err := json.Unmarshal(data, &seconds); err != nil {
		return err
	}
	if seconds == nil {
		*d = 0
		return nil
	}
	*d = Duration(time.Duration(*seconds * float64(time.Second)))
	return nil
}

// loadMCPConfig 读取 MCP 服务器配置。
//
// 配置文件默认位于配置目录，可用 EGENT_MCP_CONFIG 指向其他路径；
// 文件不存在表示不启用任何 MCP 服务器。
func loadMCPConfig(configDir string) (MCP, error) {
	path := pickString(
		env("EGENT_MCP_CONFIG", ""),
		nil,
		filepath.Join(configDir, MCPFileName),
	)
	absolutePath, err := filepath.Abs(expandUserPath(path))
	if err != nil {
		return MCP{}, fmt.Errorf("resolve mcp config path: %w", err)
	}

	content, err := os.ReadFile(absolutePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MCP{File: absolutePath}, nil
		}
		return MCP{}, fmt.Errorf("read mcp config file %s: %w", absolutePath, err)
	}

	file := struct {
		// StartupTimeout 是全局握手超时，缺省时取默认值。
		StartupTimeout Duration `json:"startup_timeout_seconds"`
		// ToolTimeout 是全局工具调用超时，缺省时取默认值。
		ToolTimeout Duration `json:"tool_timeout_seconds"`
		// Servers 按名称保存各服务器的原始配置。
		Servers map[string]json.RawMessage `json:"servers"`
	}{
		StartupTimeout: defaultMCPStartupTimeout,
		ToolTimeout:    defaultMCPToolTimeout,
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return MCP{}, fmt.Errorf(
			"parse mcp config file %s: %w",
			absolutePath,
			err,
		)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return MCP{}, fmt.Errorf(
			"parse mcp config file %s: unexpected trailing content",
			absolutePath,
		)
	}

	if file.StartupTimeout <= 0 {
		return MCP{}, fmt.Errorf(
			"parse mcp config file %s: startup_timeout_seconds must be greater than zero",
			absolutePath,
		)
	}
	if file.ToolTimeout < 0 {
		return MCP{}, fmt.Errorf(
			"parse mcp config file %s: tool_timeout_seconds must not be negative",
			absolutePath,
		)
	}

	names := make([]string, 0, len(file.Servers))
	for name := range file.Servers {
		names = append(names, name)
	}
	sort.Strings(names)

	servers := make([]MCPServer, 0, len(names))
	for _, name := range names {
		server, enabled, err := parseMCPServer(name, file.Servers[name], absolutePath)
		if err != nil {
			return MCP{}, err
		}
		if !enabled {
			continue
		}
		servers = append(servers, server)
	}
	return MCP{
		File:           absolutePath,
		StartupTimeout: file.StartupTimeout,
		ToolTimeout:    file.ToolTimeout,
		Servers:        servers,
	}, nil
}

// parseMCPServer 解析单个服务器配置，并补全默认值、推断值和路径展开。
//
// 先写入默认值再解码，JSON 中缺失的字段就保持默认，因此不需要区分
// “未设置”和“零值”的指针字段。
func parseMCPServer(
	name string,
	raw json.RawMessage,
	path string,
) (MCPServer, bool, error) {
	server := MCPServer{
		Name:    name,
		Enabled: true,
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&server); err != nil {
		return MCPServer{}, false, fmt.Errorf(
			"parse mcp config file %s: server %q: %w",
			path,
			name,
			err,
		)
	}
	if !server.Enabled {
		return MCPServer{}, false, nil
	}
	if err := resolveMCPServer(&server); err != nil {
		return MCPServer{}, false, fmt.Errorf("mcp server %q: %w", name, err)
	}
	return server, true, nil
}

// resolveMCPServer 展开环境变量引用、归一化配置并校验取值。
func resolveMCPServer(server *MCPServer) error {
	command, err := expandRequiredValue("command", server.Command)
	if err != nil {
		return err
	}
	server.Command = strings.TrimSpace(command)

	url, err := expandRequiredValue("url", server.URL)
	if err != nil {
		return err
	}
	server.URL = strings.TrimSpace(url)

	args := make([]string, len(server.Args))
	for index, argument := range server.Args {
		expanded, err := expandRequiredValue(
			fmt.Sprintf("args[%d]", index),
			argument,
		)
		if err != nil {
			return err
		}
		args[index] = expanded
	}
	server.Args = args

	cwd, err := expandRequiredValue("cwd", server.Cwd)
	if err != nil {
		return err
	}
	server.Cwd = expandUserPath(strings.TrimSpace(cwd))

	transport, err := resolveMCPTransport(
		server.Transport,
		server.Command,
		server.URL,
	)
	if err != nil {
		return err
	}
	server.Transport = transport

	headers, err := expandMCPHeaders(server.Headers)
	if err != nil {
		return err
	}
	server.Headers = headers
	return server.Validate()
}

// Validate 校验服务器配置的最小可用条件。
//
// 配置加载和 MCP 客户端共用这一处校验，避免两条入口的判断不一致。
func (s MCPServer) Validate() error {
	if !mcpServerNamePattern.MatchString(s.Name) {
		return fmt.Errorf("name must match %s", mcpServerNamePattern.String())
	}
	switch s.Transport {
	case MCPTransportStdio:
		if strings.TrimSpace(s.Command) == "" {
			return fmt.Errorf("command is required for the stdio transport")
		}
		if strings.TrimSpace(s.URL) != "" {
			return fmt.Errorf("url is not allowed for the stdio transport")
		}
	case MCPTransportHTTP:
		if strings.TrimSpace(s.URL) == "" {
			return fmt.Errorf("url is required for the http transport")
		}
		if strings.TrimSpace(s.Command) != "" {
			return fmt.Errorf("command is not allowed for the http transport")
		}
	default:
		return fmt.Errorf(
			"transport must be %q or %q",
			MCPTransportStdio,
			MCPTransportHTTP,
		)
	}
	return nil
}

// resolveMCPTransport 推断传输方式；字段之间的冲突交给 Validate 报告。
func resolveMCPTransport(
	declared MCPTransport,
	command string,
	url string,
) (MCPTransport, error) {
	value := MCPTransport(strings.ToLower(strings.TrimSpace(string(declared))))
	if value != "" {
		return value, nil
	}
	switch {
	case command != "" && url == "":
		return MCPTransportStdio, nil
	case url != "" && command == "":
		return MCPTransportHTTP, nil
	case command != "" && url != "":
		return "", fmt.Errorf(
			"command and url are mutually exclusive; set transport explicitly",
		)
	default:
		return "", fmt.Errorf("command or url is required")
	}
}

// expandRequiredValue 展开必需字段中的 {{VAR}} 环境变量引用。
//
// 串联参数缺值会让命令变形或连到错误端点，因此引用取不到值时直接报错。
func expandRequiredValue(field string, value string) (string, error) {
	expanded, missing, err := expandEnvValue(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", field, err)
	}
	if missing {
		return "", fmt.Errorf(
			"%s references an environment variable that is not set",
			field,
		)
	}
	return expanded, nil
}

// expandMCPHeaders 展开请求头值中的 {{VAR}} 环境变量引用。
//
// 请求头是可选的附加信息，凭证缺失时跳过整条请求头，避免发出 "Bearer "
// 这类会被服务端拒绝的值。
func expandMCPHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) == 0 {
		return nil, nil
	}

	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)

	resolved := make(map[string]string, len(headers))
	for _, name := range names {
		expanded, missing, err := expandEnvValue(headers[name])
		if err != nil {
			return nil, fmt.Errorf("header %q: %w", name, err)
		}
		if missing {
			continue
		}
		resolved[name] = expanded
	}
	if len(resolved) == 0 {
		return nil, nil
	}
	return resolved, nil
}

// expandEnvValue 展开字符串中的 {{VAR}} 引用，并报告是否有引用取不到值。
func expandEnvValue(value string) (string, bool, error) {
	if stripped := mcpEnvPlaceholder.ReplaceAllString(value, ""); strings.Contains(stripped, "{{") ||
		strings.Contains(stripped, "}}") {
		return "", false, fmt.Errorf("invalid {{VAR}} placeholder")
	}

	missing := false
	expanded := mcpEnvPlaceholder.ReplaceAllStringFunc(value, func(match string) string {
		resolved := os.Getenv(match[2 : len(match)-2])
		if strings.TrimSpace(resolved) == "" {
			missing = true
			return ""
		}
		return resolved
	})
	return expanded, missing, nil
}
