package observability

import (
	"encoding/json"
	"strings"

	"github.com/jiawei666/egent/application/model"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// requestTraceView 是写入 generation 输入的模型请求视图。
type requestTraceView struct {
	// Model 是请求使用的模型标识。
	Model string `json:"model"`
	// Messages 是按顺序发送给模型的消息。
	Messages []messageTraceView `json:"messages"`
	// Tools 是本次请求提供给模型的工具定义。
	Tools []toolDefinitionTraceView `json:"tools,omitempty"`
	// MaxTokens 是本次响应的输出 token 上限。
	MaxTokens int `json:"max_tokens,omitempty"`
}

// messageTraceView 是一条模型消息的 trace 视图。
type messageTraceView struct {
	// Role 是消息在模型协议中的角色。
	Role convmessage.Role `json:"role"`
	// Content 是消息正文，使用 ChatML 兼容的字符串格式。
	Content string `json:"content"`
	// ToolCalls 是助手发起的工具调用。
	ToolCalls []toolCallTraceView `json:"tool_calls,omitempty"`
	// ToolCallID 是工具结果关联的调用标识。
	ToolCallID string `json:"tool_call_id,omitempty"`
	// Thinking 是模型返回的推理内容。
	Thinking []thinkingTraceView `json:"thinking,omitempty"`
}

// toolCallTraceView 是 ChatML 兼容的工具调用视图。
type toolCallTraceView struct {
	// ID 是工具调用标识。
	ID string `json:"id"`
	// Name 是工具名称。
	Name string `json:"name"`
	// Arguments 是工具调用的 JSON 参数字符串。
	Arguments string `json:"arguments"`
	// Type 是调用类型。
	Type string `json:"type,omitempty"`
}

// thinkingTraceView 是 ChatML 兼容的推理内容视图。
type thinkingTraceView struct {
	// Type 是推理分段类型。
	Type string `json:"type"`
	// Content 是推理正文。
	Content string `json:"content"`
}

// toolDefinitionTraceView 是模型可见工具定义的 trace 视图。
type toolDefinitionTraceView struct {
	// Name 是工具名称。
	Name string `json:"name"`
	// Description 是工具用途说明。
	Description string `json:"description"`
	// Parameters 是工具参数 JSON Schema。
	Parameters any `json:"parameters,omitempty"`
}

// responseTraceView 是写入 generation 输出的模型响应视图。
type responseTraceView struct {
	// ID 是提供商返回的响应标识。
	ID string `json:"id,omitempty"`
	// Message 是归一化后的助手消息。
	Message messageTraceView `json:"message"`
	// StopReason 是模型停止生成的原因。
	StopReason agentmodel.LLMStopReason `json:"stop_reason,omitempty"`
	// Usage 是本次模型调用的 token 用量。
	Usage usageTraceView `json:"usage"`
}

// usageTraceView 是一次模型调用的 token 用量视图。
type usageTraceView struct {
	// InputTokens 是输入 token 数。
	InputTokens int `json:"input_tokens"`
	// OutputTokens 是输出 token 数。
	OutputTokens int `json:"output_tokens"`
	// TotalTokens 是总 token 数。
	TotalTokens int `json:"total_tokens"`
	// CachedInputTokens 是缓存读取的输入 token 数。
	CachedInputTokens int `json:"cached_input_tokens,omitempty"`
}

// turnInputTraceView 是写入根 Agent observation 的轮次输入视图。
type turnInputTraceView struct {
	// Messages 是本轮开始时模型可见的消息。
	Messages []messageTraceView `json:"messages"`
}

// turnResultTraceView 是写入根 Agent observation 的轮次结果视图。
type turnResultTraceView struct {
	// Message 是最终助手消息。
	Message messageTraceView `json:"message"`
	// Usage 是本轮累计 token 用量。
	Usage usageTraceView `json:"usage"`
}

// stepTraceView 是写入 Step chain observation 的结束状态。
type stepTraceView struct {
	// Done 表示当前轮次是否在该步骤完成。
	Done bool `json:"done"`
}

// toolInputTraceView 是一次工具调用的输入视图。
type toolInputTraceView struct {
	// CallID 是工具调用关联标识。
	CallID string `json:"call_id"`
	// Name 是工具名称。
	Name string `json:"name"`
	// Arguments 是工具调用的 JSON 参数。
	Arguments any `json:"arguments,omitempty"`
}

// toolResultTraceView 是一次工具调用的结果视图。
type toolResultTraceView struct {
	// Content 是工具返回的文本。
	Content string `json:"content"`
	// IsError 表示工具是否返回错误。
	IsError bool `json:"is_error,omitempty"`
}

// newRequestTraceView 把实际模型请求转换成可读 JSON 视图。
func newRequestTraceView(request agentmodel.LLMRequest) requestTraceView {
	tools := make([]toolDefinitionTraceView, 0, len(request.Tools))
	for _, tool := range request.Tools {
		tools = append(tools, toolDefinitionTraceView{
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  rawJSONValue(tool.InputSchema),
		})
	}
	messages := newMessagesTraceView(request.Messages)
	if request.RuntimeContext != "" {
		messages = append(
			[]messageTraceView{{
				Role:    convmessage.RoleUser,
				Content: request.RuntimeContext,
			}},
			messages...,
		)
	}
	if request.InitialInstruction != "" {
		messages = append(
			[]messageTraceView{{
				Role:    convmessage.RoleSystem,
				Content: request.InitialInstruction,
			}},
			messages...,
		)
	}
	return requestTraceView{
		Model:     request.Model,
		Messages:  messages,
		Tools:     tools,
		MaxTokens: request.MaxTokens,
	}
}

// newResponseTraceView 把归一化模型响应转换成 trace 视图。
func newResponseTraceView(response model.LLMResponse) responseTraceView {
	return responseTraceView{
		ID:         response.ID,
		Message:    newMessageTraceView(response.Message),
		StopReason: response.StopReason,
		Usage:      newUsageTraceView(response.Usage),
	}
}

// newMessagesTraceView 转换一组模型消息。
func newMessagesTraceView(messages []convmessage.Message) []messageTraceView {
	views := make([]messageTraceView, 0, len(messages))
	for _, message := range messages {
		if message.Role == convmessage.RoleTool {
			toolResults := newToolResultTraceViews(message)
			if len(toolResults) > 0 {
				views = append(views, toolResults...)
				continue
			}
		}
		views = append(views, newMessageTraceView(message))
	}
	return views
}

// newMessageTraceView 转换一条模型消息。
func newMessageTraceView(message convmessage.Message) messageTraceView {
	var content strings.Builder
	toolCalls := make([]toolCallTraceView, 0)
	thinking := make([]thinkingTraceView, 0)
	toolCallID := ""
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.TextPart:
			content.WriteString(value.Text)
		case *convmessage.TextPart:
			if value != nil {
				content.WriteString(value.Text)
			}
		case convmessage.ReasoningPart:
			thinking = append(thinking, newThinkingTraceView(value))
		case *convmessage.ReasoningPart:
			if value != nil {
				thinking = append(thinking, newThinkingTraceView(*value))
			}
		case convmessage.ToolCallPart:
			toolCalls = append(toolCalls, newToolCallTraceView(value))
		case *convmessage.ToolCallPart:
			if value != nil {
				toolCalls = append(toolCalls, newToolCallTraceView(*value))
			}
		case convmessage.ToolResultPart:
			content.WriteString(value.Content)
			if toolCallID == "" {
				toolCallID = value.CallID
			}
		case *convmessage.ToolResultPart:
			if value != nil {
				content.WriteString(value.Content)
				if toolCallID == "" {
					toolCallID = value.CallID
				}
			}
		case convmessage.WebSearchPart:
			content.WriteString(webSearchTraceText(value))
		case *convmessage.WebSearchPart:
			if value != nil {
				content.WriteString(webSearchTraceText(*value))
			}
		}
	}
	return messageTraceView{
		Role:       message.Role,
		Content:    content.String(),
		ToolCalls:  toolCalls,
		ToolCallID: toolCallID,
		Thinking:   thinking,
	}
}

// newToolResultTraceViews 把一条工具消息拆成 ChatML 可识别的一条或多条结果。
func newToolResultTraceViews(message convmessage.Message) []messageTraceView {
	views := make([]messageTraceView, 0, len(message.Parts))
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.ToolResultPart:
			views = append(views, messageTraceView{
				Role:       convmessage.RoleTool,
				Content:    value.Content,
				ToolCallID: value.CallID,
			})
		case *convmessage.ToolResultPart:
			if value != nil {
				views = append(views, messageTraceView{
					Role:       convmessage.RoleTool,
					Content:    value.Content,
					ToolCallID: value.CallID,
				})
			}
		}
	}
	return views
}

// webSearchTraceText 把联网搜索分段格式化为追踪视图文本。
func webSearchTraceText(part convmessage.WebSearchPart) string {
	var builder strings.Builder
	if part.Query != "" {
		builder.WriteString("web_search: ")
		builder.WriteString(part.Query)
	}
	if sources := part.SourcesText(); sources != "" {
		if builder.Len() > 0 {
			builder.WriteString("\n")
		}
		builder.WriteString(sources)
	}
	return builder.String()
}

// newToolCallTraceView 转换一次工具调用。
func newToolCallTraceView(part convmessage.ToolCallPart) toolCallTraceView {
	arguments := string(part.Arguments)
	if strings.TrimSpace(arguments) == "" {
		arguments = "{}"
	}
	return toolCallTraceView{
		ID:        part.CallID,
		Name:      part.Name,
		Arguments: arguments,
		Type:      "function",
	}
}

// newThinkingTraceView 转换一段推理内容。
func newThinkingTraceView(part convmessage.ReasoningPart) thinkingTraceView {
	return thinkingTraceView{
		Type:    "thinking",
		Content: part.Content,
	}
}

// newUsageTraceView 转换 token 用量。
func newUsageTraceView(usage modelcontext.LLMUsage) usageTraceView {
	return usageTraceView{
		InputTokens:       usage.InputTokens,
		OutputTokens:      usage.OutputTokens,
		TotalTokens:       usage.TotalTokens,
		CachedInputTokens: usage.CachedInputTokens,
	}
}

// rawJSONValue 把原始 JSON 转换为可再次编码的值，非法 JSON 保留为文本。
func rawJSONValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	return value
}
