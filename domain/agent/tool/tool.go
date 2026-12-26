// Package tool 维护工具执行规则：工具定义、结果与并发分批。
package tool

import (
	"encoding/json"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// ToolDefinition 是展示给模型的提供商无关工具描述。
type ToolDefinition struct {
	// Name 是工具调用的稳定名称。
	Name string `json:"name"`
	// Description 是工具用途说明。
	Description string `json:"description"`
	// InputSchema 是工具参数的 JSON Schema。
	InputSchema json.RawMessage `json:"input_schema"`
}

// ToolResult 是工具执行后返回给模型的内容。
type ToolResult struct {
	// CallID 是产生该结果的工具调用标识，事件流据此关联调用与结果。
	CallID string `json:"call_id,omitempty"`
	// Content 是工具输出文本。
	Content string `json:"content"`
	// ContentParts 是追加在文本结果后的图片或文档分段。
	ContentParts []convmessage.ContentPart `json:"content_parts,omitempty"`
	// IsError 表示工具执行是否失败。
	IsError bool `json:"is_error,omitempty"`
	// FileChanges 是本次工具执行产生的文件改动，仅用于观察和渲染。
	FileChanges []FileChange `json:"file_changes,omitempty"`
}

// FileChangeKind 标识文件改动的种类。
type FileChangeKind string

const (
	// FileChangeAdded 表示新建文件。
	FileChangeAdded FileChangeKind = "added"
	// FileChangeUpdated 表示修改已有文件。
	FileChangeUpdated FileChangeKind = "updated"
	// FileChangeDeleted 表示删除文件。
	FileChangeDeleted FileChangeKind = "deleted"
)

// FileChange 描述一次工具调用对单个文件产生的结构化改动。
type FileChange struct {
	// Path 是面向调用方的文件路径。
	Path string `json:"path"`
	// Kind 是文件改动种类。
	Kind FileChangeKind `json:"kind"`
	// UnifiedDiff 是供观察层展示的统一 diff；无内容变化时为空。
	UnifiedDiff string `json:"unified_diff,omitempty"`
	// AddedLines 是新增行数。
	AddedLines int `json:"added_lines,omitempty"`
	// RemovedLines 是删除行数。
	RemovedLines int `json:"removed_lines,omitempty"`
}
