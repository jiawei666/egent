package config

import (
	"time"
)

// Provider 标识所使用的 LLM 提供商。
type Provider string

const (
	// ProviderOpenAI 表示 OpenAI 兼容接口。
	ProviderOpenAI Provider = "openai"
	// ProviderAnthropic 表示 Anthropic 接口。
	ProviderAnthropic Provider = "anthropic"
)

// Config 是应用启动时加载的完整配置。
type Config struct {
	// Dir 是配置目录的绝对路径。
	Dir string
	// File 是实际读取的主配置文件路径，文件可能尚不存在。
	File string
	// DevMode 表示本次启动使用仓库内 .env，不读写用户配置目录下的状态文件。
	DevMode bool
	// TimeZone 是会话时间使用的时区。
	TimeZone TimeZone
	// LLM 是语言模型连接配置。
	LLM LLM
	// SQLite 是本地数据库配置。
	SQLite SQLite
	// Logging 是进程日志配置。
	Logging Logging
	// Tools 是工具执行配置。
	Tools Tools
	// Agent 是 ReAct 循环的步数预算策略。
	Agent Agent
	// Context 是上下文管理策略。
	Context Context
	// Observability 是 Langfuse/OTLP 链路追踪配置。
	Observability Observability
	// MCP 是外部 MCP 服务器配置。
	MCP MCP
}

// Default 由 Load 填充一次，供应用其他部分引用。
var Default Config

// TimeZone 保存时区名称和已解析的位置信息。
type TimeZone struct {
	// Name 是时区名称。
	Name string
	// Location 是 Go 时间库使用的已解析时区。
	Location *time.Location
}

// LLM 保存模型选择和提供商连接配置。
type LLM struct {
	// Provider 是当前使用的模型提供商。
	Provider Provider
	// Model 是启动时显式指定的模型；为空时由启动流程按本机选中记录和
	// 提供商模型列表决定。
	Model string
	// ModelFromEnv 表示 Model 来自环境变量，启动时不再被本机选中记录覆盖。
	ModelFromEnv bool
	// SubagentModel 是子 Agent 使用的模型；为空时跟随主 Agent 的当前模型。
	SubagentModel string
	// ContextWindow 是从内置模型表解析出的上下文窗口 token 上限。
	ContextWindow int
	// MaxTokens 是单次响应固定的最大 token 数。
	MaxTokens int
	// ReasoningSummary 是向模型请求的推理摘要级别；由配置层固定为
	// DefaultReasoningSummary，适配器不在请求构造处内联该协议值。
	ReasoningSummary string
	// WebSearch 表示是否请求提供商在服务端执行联网搜索。
	WebSearch bool
	// APIKey 是当前模型提供商的访问密钥。
	APIKey string
	// BaseURL 是可选的自定义 API 地址，留空时使用对应协议的官方地址。
	BaseURL string
}

// SQLite 保存本地 SQLite 数据库配置。
type SQLite struct {
	// Path 是数据库文件路径。
	Path string
}

// Logging 保存进程日志文件配置。
type Logging struct {
	// Path 是日志文件路径。
	Path string
}

// Tools 保存工具执行环境配置。
type Tools struct {
	// WorkingDirectory 是文件工具和命令工具使用的默认工作目录。
	WorkingDirectory string
}

// Agent 保存单个轮次的步数预算策略。
type Agent struct {
	// StepBudgetWarnings 是轮次内触发步数提醒的阈值，按升序排列，
	// 末项是本轮的硬停点。
	StepBudgetWarnings []int
}

// defaultStepBudgetWarnings 返回步数提醒阈值的默认值副本。
//
// 首项与旧的硬停步数一致，保证原本能跑完的轮次不会收到提醒；末项 1024
// 是硬停点，留出足够余量让模型自行收尾。
func defaultStepBudgetWarnings() []int {
	return []int{100, 250, 450, 700, 1024}
}

// Context 包含与具体模型无关的历史管理策略。
//
// 上下文窗口和输出上限属于所选模型，不放在这里配置。
type Context struct {
	// TriggerRatio 是触发压缩的上下文占用比例阈值。
	TriggerRatio float64
	// HeadroomRatio 是压缩时为后续生成预留的上下文比例。
	HeadroomRatio float64
	// RetainRatio 是压缩后建议保留的原始上下文比例。
	RetainRatio float64
	// ToolResultMaxBytes 是单条工具结果持久化前的最大字节数。
	ToolResultMaxBytes int
	// SummaryMaxTokens 是生成压缩摘要时允许的最大 token 数。
	SummaryMaxTokens int
}

// Observability 保存外部链路追踪后端的连接和采集配置。
type Observability struct {
	// Enabled 表示是否启用链路追踪导出。
	Enabled bool
	// Endpoint 是 Langfuse OTLP/HTTP 基础地址。
	Endpoint string
	// PublicKey 是 Langfuse 项目的 public key。
	PublicKey string
	// SecretKey 是 Langfuse 项目的 secret key。
	SecretKey string
	// ServiceName 是上报到追踪后端的服务名称。
	ServiceName string
	// CaptureContent 表示是否把提示词和工具结果写入 trace。
	CaptureContent bool
	// SampleRatio 是根 trace 的采样比例，范围是 [0, 1]。
	SampleRatio float64
}

// MCP 保存外部 MCP 服务器配置。
type MCP struct {
	// File 是实际读取的 MCP 配置文件路径。
	File string
	// StartupTimeout 是握手和首次工具发现的超时，对所有服务器生效。
	StartupTimeout Duration
	// ToolTimeout 是单次工具调用的超时，零值表示不额外限制，对所有服务器生效。
	ToolTimeout Duration
	// Servers 是已启用服务器，按名称排序。
	Servers []MCPServer
}

// MCPTransport 标识 MCP 服务器的传输方式。
type MCPTransport string

const (
	// MCPTransportStdio 表示通过子进程标准输入输出通信。
	MCPTransportStdio MCPTransport = "stdio"
	// MCPTransportHTTP 表示通过 streamable HTTP 端点通信。
	MCPTransportHTTP MCPTransport = "http"
)

// MCPServer 描述一个 MCP 服务器的连接和工具策略。
//
// 该结构体同时是 mcp.json 中一条服务器配置和运行配置：解析时先填入默认值
// 再覆盖用户填写的字段，随后补齐传输推断、请求头和环境变量路径。
type MCPServer struct {
	// Name 是服务器名称，也是工具名前缀；取自 mcp.json 中的键。
	Name string `json:"-"`
	// Enabled 表示是否启用该服务器，默认 true；仅在解析配置时生效。
	Enabled bool `json:"enabled"`
	// Transport 是传输方式，留空时按 command 或 url 推断。
	Transport MCPTransport `json:"transport"`
	// Command 是 stdio 传输启动的可执行文件。
	Command string `json:"command"`
	// Args 是 stdio 传输的启动参数。
	Args []string `json:"args"`
	// Cwd 是 stdio 子进程的工作目录。
	Cwd string `json:"cwd"`
	// URL 是 http 传输的服务端点。
	URL string `json:"url"`
	// Headers 是 http 传输附加的请求头，值支持 {{VAR}} 环境变量引用。
	Headers map[string]string `json:"headers"`
	// EnabledTools 非空时只暴露列出的工具。
	EnabledTools []string `json:"enabled_tools"`
	// DisabledTools 列出始终不暴露的工具。
	DisabledTools []string `json:"disabled_tools"`
}
