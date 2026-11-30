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
	// Context 是上下文管理策略。
	Context Context
	// Observability 是 Langfuse/OTLP 链路追踪配置。
	Observability Observability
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
	// Model 是请求使用的模型标识。
	Model string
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
