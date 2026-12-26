package mcp

// LoadResult 描述后台 MCP 加载的最终结果。
type LoadResult struct {
	// ReadyServers 是成功连接的服务器数量。
	ReadyServers int
	// Tools 是暴露给模型的工具数量。
	Tools int
	// Failures 是未连接成功的服务器说明，已格式化为可展示文本。
	Failures []string
	// Err 是整体加载失败的原因，单个服务器失败不放在这里。
	Err error
}
