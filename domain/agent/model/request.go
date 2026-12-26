// Package model 维护模型交互规则：完整请求、响应事实与重试策略。
package model

import (
	"crypto/sha256"
	"encoding/hex"

	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// LLMRequest 包含一次模型请求所需的信息。
//
// MaxTokens 可以为零，表示由具体提供商实现选择默认值。
type LLMRequest struct {
	// Model 是要调用的模型标识。
	Model string
	// InitialInstruction 是模型请求使用的基础系统指令。
	InitialInstruction string
	// RuntimeContext 是模型可见但不持久化的 user 角色运行时上下文。
	RuntimeContext string
	// Messages 是按顺序发送给模型的可见消息。
	Messages []convmessage.Message
	// Tools 是本次请求允许模型调用的工具定义。
	Tools []agenttool.ToolDefinition
	// WebSearch 表示是否请求提供商在服务端执行联网搜索。
	//
	// 该能力由提供商原生工具实现，不经过本地工具注册表。
	WebSearch bool
	// MaxTokens 是本次响应允许生成的最大 token 数。
	MaxTokens int
	// ContextAnchor 是上一次真实请求的用量锚，只由上下文管理器读取。
	//
	// 和 Message.Source 一样，它属于宿主侧记账信息，不序列化到提供商请求。
	ContextAnchor modelcontext.ContextAnchor
	// CaptureRawRequest 仅供观测中间件按次请求原生正文，不传给供应商。
	CaptureRawRequest bool `json:"-"`
}

// HistoryRequest 只传递历史投影需要的请求信息，工具定义由智能体维护。
func (request LLMRequest) HistoryRequest() modelcontext.HistoryRequest {
	const (
		requestOverhead     = 8
		contentPartOverhead = 4
		messageOverhead     = 4
		toolDefinitionCost  = 8
	)
	raw := requestOverhead
	raw += modelcontext.EstimateText(request.InitialInstruction)
	if request.InitialInstruction != "" {
		raw += contentPartOverhead
	}
	raw += modelcontext.EstimateText(request.RuntimeContext)
	if request.RuntimeContext != "" {
		raw += messageOverhead + contentPartOverhead
	}

	for _, tool := range request.Tools {
		raw += toolDefinitionCost
		raw += modelcontext.EstimateText(tool.Name)
		raw += modelcontext.EstimateText(tool.Description)
		raw += modelcontext.EstimateText(string(tool.InputSchema))
	}
	return modelcontext.HistoryRequest{
		Model: request.Model, InitialInstruction: request.InitialInstruction,
		Messages: request.Messages, MaxTokens: request.MaxTokens, ContextAnchor: request.ContextAnchor,
		PromptTokens: raw, Envelope: anchorEnvelope(request),
	}
}

// WithHistory 将投影结果装回请求，保留指令、工具和外部能力配置。
func (request LLMRequest) WithHistory(view modelcontext.HistoryRequest) LLMRequest {
	request.Messages = view.Messages
	request.MaxTokens = view.MaxTokens
	return request
}

// anchorEnvelope 返回请求信封指纹。
//
// 模型、系统指令或工具集变化都会让上一次的真实用量锚失去意义：同样的历史
// 在新信封下的 token 数不再可比，继续使用会低估或高估输入。
func anchorEnvelope(request LLMRequest) string {
	hash := sha256.New()
	hash.Write([]byte(request.Model))
	hash.Write([]byte{0})
	hash.Write([]byte(request.InitialInstruction))
	hash.Write([]byte{0})
	// 运行时上下文（工作目录、AGENTS.md）会随会话目录变化，也算信封的一部分。
	hash.Write([]byte(request.RuntimeContext))
	if request.WebSearch {
		hash.Write([]byte{0, 1})
	}
	for _, tool := range request.Tools {
		hash.Write([]byte{0})
		hash.Write([]byte(tool.Name))
		hash.Write([]byte{0})
		hash.Write([]byte(tool.Description))
		hash.Write([]byte{0})
		hash.Write(tool.InputSchema)
	}
	return hex.EncodeToString(hash.Sum(nil)[:8])
}
