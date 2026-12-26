package client

// ModelSwitcher 是应用层提供的模型切换入口。
//
// 列表为空时不支持 /model；切换只影响之后启动的轮次。
type ModelSwitcher interface {
	// Models 返回可切换的模型标识列表。
	Models() []string
	// CurrentModel 返回当前模型标识。
	CurrentModel() string
	// CurrentContextWindow 返回当前模型的上下文窗口 token 上限。
	CurrentContextWindow() int
	// SetModel 切换当前模型并持久化选中记录。
	SetModel(name string) error
}

// MCPLoadResult 描述后台 MCP 加载的最终结果。
type MCPLoadResult struct {
	// ReadyServers 是成功连接的服务器数量。
	ReadyServers int
	// Tools 是暴露给模型的工具数量。
	Tools int
	// Failures 是未连接成功的服务器说明，已格式化为可展示文本。
	Failures []string
	// Err 是整体加载失败的原因，单个服务器失败不放在这里。
	Err error
}
