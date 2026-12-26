package client

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// Info 描述已连接内核的实例及启动状态。
type Info struct {
	// ProtocolVersion 是内核支持的协议版本。
	ProtocolVersion string
	// InstanceID 标识当前内核实例。
	InstanceID string
	// WorkingDirectory 是服务进程的启动目录。
	WorkingDirectory string
	// LogPath 是服务进程的日志路径。
	LogPath string
	// MCPLoading 表示内核仍在后台加载工具，此时 CreateSession 和 StartTurn 会被拒绝。
	MCPLoading bool
	// MCP 是当前工具加载结果。
	MCP MCPLoadResult
}

// GetInfo 查询共享内核的身份和工具加载状态。
//
// 只返回当前快照，不做等待：Connect 回来时工具可能还在加载。
// 启动轮次前需要工具就绪的入口（一次性命令）自己按 MCPLoading 轮询。
func (c *Client) GetInfo(ctx context.Context) (Info, error) {
	response, err := c.system.GetInfo(ctx, connect.NewRequest(&egentv2.GetInfoRequest{}))
	if err != nil {
		return Info{}, err
	}
	msg := response.Msg
	mcp := msg.GetMcp()
	info := Info{
		ProtocolVersion:  msg.GetProtocolVersion(),
		InstanceID:       msg.GetKernelInstanceId(),
		WorkingDirectory: msg.GetWorkingDirectory(),
		LogPath:          msg.GetLogPath(),
		MCPLoading:       mcp.GetLoading(),
		MCP: MCPLoadResult{
			ReadyServers: int(mcp.GetReadyServers()),
			Tools:        int(mcp.GetTools()),
			Failures:     mcp.GetFailures(),
		},
	}
	if failure := mcp.GetFailure(); failure != nil {
		info.MCP.Err = errors.New(failure.GetMessage())
	}
	return info, nil
}

// modelSwitcher 保存终端已展示的模型快照，选择后以服务端返回值刷新。
type modelSwitcher struct {
	// ctx 随终端退出取消。
	ctx context.Context
	// client 负责发送模型选择请求。
	client *Client
	// names 是模型菜单的选项。
	names []string
	// current 是上次确认的模型。
	current *egentv2.ModelInfo
}

// ModelSwitcher 读取模型目录和当前选择，供终端的模型菜单使用。
func (c *Client) ModelSwitcher(ctx context.Context) (ModelSwitcher, error) {
	response, err := c.system.ListModels(ctx, connect.NewRequest(&egentv2.ListModelsRequest{}))
	if err != nil {
		return nil, err
	}
	m := &modelSwitcher{ctx: ctx, client: c, current: response.Msg.GetCurrent()}
	for _, model := range response.Msg.GetModels() {
		m.names = append(m.names, model.GetName())
	}
	return m, nil
}

// Models 返回模型菜单选项。
func (m *modelSwitcher) Models() []string { return m.names }

// CurrentModel 返回当前模型名称。
func (m *modelSwitcher) CurrentModel() string { return m.current.GetName() }

// CurrentContextWindow 返回当前模型的上下文窗口。
func (m *modelSwitcher) CurrentContextWindow() int { return int(m.current.GetContextWindow()) }

// SetModel 切换共享内核的默认模型。限制同步菜单请求的等待时间。
func (m *modelSwitcher) SetModel(name string) error {
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
	defer cancel()
	response, err := m.client.system.SelectModel(ctx, connect.NewRequest(&egentv2.SelectModelRequest{Name: name}))
	if err != nil {
		return err
	}
	m.current = response.Msg.GetCurrent()
	return nil
}
