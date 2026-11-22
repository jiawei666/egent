package domain

import "encoding/json"

type PartType string

const (
	PartTypeText       PartType = "text"
	PartTypeImage      PartType = "image"
	PartTypeFile       PartType = "file"
	PartTypeToolCall   PartType = "tool_call"
	PartTypeToolResult PartType = "tool_result"
	PartTypeReasoning  PartType = "reasoning"
)

type ContentPart interface {
	PartType() PartType
}

type TextPart struct {
	Text string
}

func (TextPart) PartType() PartType {
	return PartTypeText
}

type ImagePart struct {
	AssetID string
	AltText string
}

func (ImagePart) PartType() PartType {
	return PartTypeImage
}

type FilePart struct {
	AssetID   string
	FileName  string
	MediaType string
}

func (FilePart) PartType() PartType {
	return PartTypeFile
}

type ToolCallPart struct {
	CallID    string
	Name      string
	Arguments json.RawMessage
}

func (ToolCallPart) PartType() PartType {
	return PartTypeToolCall
}

type ToolResultPart struct {
	CallID  string
	Content string
	IsError bool
}

func (ToolResultPart) PartType() PartType {
	return PartTypeToolResult
}

type ReasoningPart struct {
	Content      string
	Provider     string
	ProviderData json.RawMessage
}

func (ReasoningPart) PartType() PartType {
	return PartTypeReasoning
}
