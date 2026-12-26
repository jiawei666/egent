package message

import (
	"encoding/json"
	"strings"
)

// PartType 标识消息内容分段的类型。
type PartType string

const (
	// PartTypeText 表示普通文本。
	PartTypeText PartType = "text"
	// PartTypeImage 表示图片引用。
	PartTypeImage PartType = "image"
	// PartTypeDocument 表示文档引用。
	PartTypeDocument PartType = "document"
	// PartTypeToolCall 表示模型发起的工具调用。
	PartTypeToolCall PartType = "tool_call"
	// PartTypeToolResult 表示工具执行结果。
	PartTypeToolResult PartType = "tool_result"
	// PartTypeReasoning 表示模型返回的推理内容。
	PartTypeReasoning PartType = "reasoning"
	// PartTypeWebSearch 表示模型提供商在服务端执行的联网搜索。
	PartTypeWebSearch PartType = "web_search"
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

// ImagePart 保存模型可直接读取的图片 URL。
type ImagePart struct {
	// URL 是图片地址，可以是远程 URL 或 base64 data URL。
	URL string
	// AltText 是图片的替代文本。
	AltText string
}

// PartType 返回图片分段类型。
func (ImagePart) PartType() PartType {
	return PartTypeImage
}

// DocumentPart 保存模型可直接读取的文档。
type DocumentPart struct {
	// URL 是文档的远程地址。
	URL string
	// Base64Data 是文档的 base64 编码内容，与 URL 二选一。
	Base64Data string
	// FileName 是展示给模型或用户的文件名。
	FileName string
	// MediaType 是文档的 MIME 类型。
	MediaType string
}

// PartType 返回文档分段类型。
func (DocumentPart) PartType() PartType {
	return PartTypeDocument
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
	// ContentParts 是追加在文本结果后的图片或文档分段。
	ContentParts []ContentPart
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

// WebSearchResult 是一条归一化后的联网搜索结果。
type WebSearchResult struct {
	// URL 是结果链接。
	URL string
	// Title 是结果标题。
	Title string
	// Snippet 是结果摘要。
	Snippet string
	// PageAge 是结果页面的发布或更新时间描述。
	PageAge string
}

// WebSearchPart 记录一次由模型提供商服务端执行的联网搜索。
//
// 搜索由提供商在模型回合内完成，宿主侧只做归一化、持久化和展示，不会把它
// 当作本地工具调用重新发送给模型。
type WebSearchPart struct {
	// CallID 是提供商分配的服务端搜索调用标识。
	CallID string
	// Query 是本次搜索使用的查询。
	Query string
	// Status 是提供商报告的搜索状态。
	Status string
	// Results 是归一化后的搜索结果。
	Results []WebSearchResult
	// Provider 是执行搜索的提供商标识。
	Provider string
}

// PartType 返回联网搜索分段类型。
func (WebSearchPart) PartType() PartType {
	return PartTypeWebSearch
}

// SourcesText 返回便于展示的来源列表；没有结果时返回空字符串。
func (p WebSearchPart) SourcesText() string {
	lines := make([]string, 0, len(p.Results))
	for _, result := range p.Results {
		title := strings.TrimSpace(result.Title)
		if title == "" {
			title = strings.TrimSpace(result.URL)
		}
		if title == "" {
			continue
		}
		line := "- "
		if result.URL != "" {
			line += "[" + title + "](" + result.URL + ")"
		} else {
			line += title
		}
		if result.PageAge != "" {
			line += " (" + result.PageAge + ")"
		}
		if result.Snippet != "" {
			line += ": " + result.Snippet
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
