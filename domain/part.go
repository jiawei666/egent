package domain

import "encoding/json"

// PartType 标识消息内容分段的类型。
type PartType string

const (
	// PartTypeText 表示普通文本。
	PartTypeText PartType = "text"
	// PartTypeImage 表示图片引用。
	PartTypeImage PartType = "image"
	// PartTypeFile 表示文件引用。
	PartTypeFile PartType = "file"
	// PartTypeToolCall 表示模型发起的工具调用。
	PartTypeToolCall PartType = "tool_call"
	// PartTypeToolResult 表示工具执行结果。
	PartTypeToolResult PartType = "tool_result"
	// PartTypeReasoning 表示模型返回的推理内容。
	PartTypeReasoning PartType = "reasoning"
)

// ContentPart 是消息内容分段必须实现的统一接口。
type ContentPart interface {
	// PartType 返回分段的类型标识。
	PartType() PartType
}

// TextPart 保存一段文本内容。
type TextPart struct {
	// Text 是文本正文。
	Text string
}

// PartType 返回文本分段类型。
func (TextPart) PartType() PartType {
	return PartTypeText
}

// ImagePart 引用一个已上传的图片附件。
type ImagePart struct {
	// AssetID 是图片附件标识。
	AssetID string
	// AltText 是图片的替代文本。
	AltText string
}

// PartType 返回图片分段类型。
func (ImagePart) PartType() PartType {
	return PartTypeImage
}

// FilePart 引用一个已上传的文件附件。
type FilePart struct {
	// AssetID 是文件附件标识。
	AssetID string
	// FileName 是文件名。
	FileName string
	// MediaType 是文件的 MIME 类型。
	MediaType string
}

// PartType 返回文件分段类型。
func (FilePart) PartType() PartType {
	return PartTypeFile
}

// ToolCallPart 表示模型发起的一次工具调用。
type ToolCallPart struct {
	// CallID 是用于关联工具结果的调用标识。
	CallID string
	// Name 是要执行的工具名称。
	Name string
	// Arguments 是工具调用的原始 JSON 参数。
	Arguments json.RawMessage
}

// PartType 返回工具调用分段类型。
func (ToolCallPart) PartType() PartType {
	return PartTypeToolCall
}

// ToolResultPart 表示一次工具调用的执行结果。
type ToolResultPart struct {
	// CallID 是所关联工具调用的标识。
	CallID string
	// Content 是返回给模型的文本结果。
	Content string
	// IsError 表示工具执行是否失败。
	IsError bool
}

// PartType 返回工具结果分段类型。
func (ToolResultPart) PartType() PartType {
	return PartTypeToolResult
}

// ReasoningPart 保存模型提供商的推理内容和关联数据。
type ReasoningPart struct {
	// Content 是推理文本。
	Content string
	// Provider 是产生推理内容的提供商标识。
	Provider string
	// ProviderData 是提供商特有的原始 JSON 数据。
	ProviderData json.RawMessage
}

// PartType 返回推理分段类型。
func (ReasoningPart) PartType() PartType {
	return PartTypeReasoning
}
