package model

import (
	"context"
	"encoding/json"

	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// LLM 是与模型提供商无关的语言模型边界。
type LLM interface {
	// Generate 执行一次非流式模型请求。
	Generate(ctx context.Context, request agentmodel.LLMRequest) (LLMResponse, error)
	// Stream 执行流式请求，并在收到增量内容时调用 onDelta。
	Stream(
		ctx context.Context,
		request agentmodel.LLMRequest,
		onDelta LLMStreamHandler,
	) (LLMResponse, error)
}

// LLMStreamHandler 接收模型增量输出；返回错误会终止流并向上传播。
type LLMStreamHandler func(agentmodel.LLMDelta) error

// LLMResponse 是一次模型请求的完整响应。
type LLMResponse struct {
	// ID 是提供商返回的响应标识。
	ID string
	// Message 是归一化后的助手消息；StopReason 不是 ToolCalls 时不得包含工具调用。
	Message convmessage.Message
	// StopReason 表示模型停止生成的原因。
	StopReason agentmodel.LLMStopReason
	// Usage 是本次请求的 token 用量。
	Usage modelcontext.LLMUsage
	// RawRequest 是本次调用的原生 JSON 正文。请求失败时也可能存在，仅用于观测。
	RawRequest json.RawMessage `json:"-"`
}
