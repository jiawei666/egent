package mcp

import (
	"fmt"
	"log/slog"
	"net/http"
	"os/exec"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jiawei666/egent/config"
)

// newTransport 按服务器配置创建 MCP 传输。
func newTransport(server config.MCPServer) (mcpgo.Transport, error) {
	switch server.Transport {
	case config.MCPTransportStdio:
		// 子进程直接继承 egent 的进程环境变量，配置项只负责拼出命令。
		command := exec.Command(server.Command, server.Args...)
		command.Dir = server.Cwd
		return &mcpgo.CommandTransport{Command: command}, nil
	case config.MCPTransportHTTP:
		return &mcpgo.StreamableClientTransport{
			Endpoint: server.URL,
			HTTPClient: &http.Client{
				Transport: headerRoundTripper{
					base:    http.DefaultTransport,
					headers: server.Headers,
				},
			},
		}, nil
	default:
		return nil, fmt.Errorf(
			"mcp: server %q: unsupported transport %q",
			server.Name,
			server.Transport,
		)
	}
}

// headerRoundTripper 为每个请求附加固定请求头。
type headerRoundTripper struct {
	// base 是实际的底层传输。
	base http.RoundTripper
	// headers 是附加到请求的请求头。
	headers map[string]string
}

// RoundTrip 复制请求、写入配置的请求头后转发给底层传输。
//
// RoundTripper 不允许修改调用方的请求，而 Request.Clone 已经深拷贝了 Header，
// 因此这里只需要补上 Header 为 nil 的情况再写入配置值。
func (t headerRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	cloned := request.Clone(request.Context())
	if len(t.headers) > 0 {
		if cloned.Header == nil {
			cloned.Header = make(http.Header, len(t.headers))
		}
		for name, value := range t.headers {
			cloned.Header.Set(name, value)
		}
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(cloned)
}

// 编译期确认传输包装实现了 http.RoundTripper。
var _ http.RoundTripper = headerRoundTripper{}

// logToolSkip 记录被服务器配置过滤掉的工具。
func logToolSkip(server string, tool string, reason string) {
	slog.Debug("skip mcp tool", "server", server, "tool", tool, "reason", reason)
}
