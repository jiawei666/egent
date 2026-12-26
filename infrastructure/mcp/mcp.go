// Package mcp 连接配置的 MCP 服务器，并把其工具转换为领域工具。
package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jiawei666/egent/application/tool"
	"github.com/jiawei666/egent/config"
)

const (
	// clientName 是上报给 MCP 服务器的客户端名称。
	clientName = "egent"
	// defaultClientVersion 是未提供版本号时上报的客户端版本。
	defaultClientVersion = "dev"
)

// Options 描述创建 MCP 客户端时的可选参数。
type Options struct {
	// Version 是上报给服务器的客户端版本号。
	Version string
}

// ServerFailure 描述一个未能连接成功的 MCP 服务器。
type ServerFailure struct {
	// Name 是服务器名称。
	Name string
	// Err 是连接或列工具失败的原因。
	Err error
}

// Client 持有全部 MCP 服务器连接及其暴露的工具。
type Client struct {
	// connections 按配置顺序保存成功连接的服务器。
	connections []*connection
	// failures 按配置顺序保存未连接成功的服务器及原因。
	failures []ServerFailure
}

// connection 保存单个 MCP 服务器的会话和已转换工具。
type connection struct {
	// server 是该服务器的运行配置。
	server config.MCPServer
	// session 是与服务器建立的 MCP 会话。
	session *mcpgo.ClientSession
	// cancel 结束该会话使用的连接上下文。
	cancel context.CancelFunc
	// tools 是按发现顺序排列的领域工具。
	tools []*remoteTool
}

// New 连接配置的 MCP 服务器并转换为领域工具。
//
// 服务器配置非法时直接返回错误；连接或列工具失败只记录告警并跳过该服务器，
// 不阻断启动。启动与工具调用超时对全部服务器生效。
func New(
	ctx context.Context,
	settings config.MCP,
	options Options,
) (*Client, error) {
	version := strings.TrimSpace(options.Version)
	if version == "" {
		version = defaultClientVersion
	}
	servers := settings.Servers
	startupTimeout := time.Duration(settings.StartupTimeout)
	toolTimeout := time.Duration(settings.ToolTimeout)

	// 配置错误是确定性问题，直接暴露；可用性错误才降级。
	for _, server := range servers {
		if err := server.Validate(); err != nil {
			return nil, fmt.Errorf("mcp: server %q: %w", server.Name, err)
		}
	}

	connections := make([]*connection, len(servers))
	failures := make([]error, len(servers))

	var group sync.WaitGroup
	for index, server := range servers {
		group.Add(1)
		go func(index int, server config.MCPServer) {
			defer group.Done()
			connected, err := connect(
				ctx,
				server,
				version,
				startupTimeout,
				toolTimeout,
			)
			if err != nil {
				failures[index] = err
				return
			}
			connections[index] = connected
		}(index, server)
	}
	group.Wait()

	client := &Client{}
	for index, server := range servers {
		if err := failures[index]; err != nil {
			client.failures = append(
				client.failures,
				ServerFailure{Name: server.Name, Err: err},
			)
			slog.Warn("mcp server unavailable", "server", server.Name, "error", err)
			continue
		}
		if connections[index] == nil {
			continue
		}
		client.connections = append(client.connections, connections[index])
	}
	return client, nil
}

// connect 建立单个服务器的会话并列出其工具。
func connect(
	ctx context.Context,
	server config.MCPServer,
	version string,
	startupTimeout time.Duration,
	toolTimeout time.Duration,
) (*connection, error) {
	transport, err := newTransport(server)
	if err != nil {
		return nil, err
	}

	sessionCtx, cancel := context.WithCancel(ctx)
	client := mcpgo.NewClient(&mcpgo.Implementation{
		Name:    clientName,
		Version: version,
	}, nil)

	type connectResult struct {
		session *mcpgo.ClientSession
		tools   []*remoteTool
		err     error
	}
	ready := make(chan connectResult, 1)
	go func() {
		session, err := client.Connect(sessionCtx, transport, nil)
		if err != nil {
			ready <- connectResult{err: fmt.Errorf(
				"mcp: connect server %q: %w",
				server.Name,
				err,
			)}
			return
		}
		remoteTools, err := listTools(sessionCtx, session)
		if err != nil {
			_ = session.Close()
			ready <- connectResult{err: fmt.Errorf(
				"mcp: list tools of server %q: %w",
				server.Name,
				err,
			)}
			return
		}
		tools, err := buildTools(server, session, remoteTools, toolTimeout)
		if err != nil {
			_ = session.Close()
			ready <- connectResult{err: err}
			return
		}
		ready <- connectResult{session: session, tools: tools}
	}()

	var timeout <-chan time.Time
	if startupTimeout > 0 {
		timer := time.NewTimer(startupTimeout)
		defer timer.Stop()
		timeout = timer.C
	}

	select {
	case result := <-ready:
		if result.err != nil {
			cancel()
			return nil, result.err
		}
		slog.Info(
			"mcp server connected",
			"server", server.Name,
			"transport", string(server.Transport),
			"tools", len(result.tools),
		)
		return &connection{
			server:  server,
			session: result.session,
			cancel:  cancel,
			tools:   result.tools,
		}, nil
	case <-timeout:
		// 取消会让握手的 ctx 立即失效，连接生命周期也绑在该 ctx 上，
		// 因此连接和子进程由取消本身回收，不需要再读 channel 等收尾。
		// goroutine 之后只会往带缓冲的 channel 写一次结果，不会泄漏。
		cancel()
		return nil, fmt.Errorf(
			"mcp: server %q did not start within %s",
			server.Name,
			startupTimeout,
		)
	}
}

// listTools 拉取服务器暴露的全部工具，并跟随分页游标。
func listTools(
	ctx context.Context,
	session *mcpgo.ClientSession,
) ([]*mcpgo.Tool, error) {
	var tools []*mcpgo.Tool
	var params *mcpgo.ListToolsParams
	for {
		result, err := session.ListTools(ctx, params)
		if err != nil {
			return nil, err
		}
		tools = append(tools, result.Tools...)
		if result.NextCursor == "" {
			return tools, nil
		}
		params = &mcpgo.ListToolsParams{Cursor: result.NextCursor}
	}
}

// Tools 返回全部 MCP 工具，按服务器和工具发现顺序排列。
func (c *Client) Tools() []tool.Tool {
	if c == nil {
		return nil
	}
	tools := make([]tool.Tool, 0, len(c.connections))
	for _, connection := range c.connections {
		for _, adapter := range connection.tools {
			tools = append(tools, adapter)
		}
	}
	return tools
}

// Servers 返回成功连接的服务器名称。
func (c *Client) Servers() []string {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.connections))
	for _, connection := range c.connections {
		names = append(names, connection.server.Name)
	}
	return names
}

// Failures 返回未连接成功的服务器，按配置顺序排列。
func (c *Client) Failures() []ServerFailure {
	if c == nil {
		return nil
	}
	return append([]ServerFailure(nil), c.failures...)
}

// Close 结束全部 MCP 会话并释放子进程。
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	var closeErr error
	for _, connection := range c.connections {
		if connection.session != nil {
			if err := connection.session.Close(); err != nil {
				closeErr = errors.Join(
					closeErr,
					fmt.Errorf("mcp: close server %q: %w", connection.server.Name, err),
				)
			}
			connection.session = nil
		}
		if connection.cancel != nil {
			connection.cancel()
			connection.cancel = nil
		}
	}
	c.connections = nil
	return closeErr
}
