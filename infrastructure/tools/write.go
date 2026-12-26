package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/jiawei666/egent/application/tool"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
)

// writeTool 创建或覆盖一个文件。
type writeTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
}

// writeInput 是 write 工具的参数。
type writeInput struct {
	// Path 是要写入的文件路径。
	Path string `json:"path"`
	// Content 是完整文件内容。
	Content string `json:"content"`
}

// Definition 返回 write 工具的描述和参数 schema。
func (t *writeTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name:        "write",
		Description: "Create or overwrite one file. Parent directories are created automatically.",
		InputSchema: objectSchema(map[string]any{
			"path":    stringProperty("Path to the file to write."),
			"content": stringProperty("Complete file content."),
		}, "path", "content"),
	}
}

// IsConcurrencySafe 报告文件写入会修改共享文件，因此必须独占执行。
func (t *writeTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return false
}

// Execute 创建父目录并写入完整文件内容。
func (t *writeTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	if err := ctx.Err(); err != nil {
		return errorResult(err)
	}
	var input writeInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if input.Path == "" {
		return errorf("path is required")
	}

	filename := t.path(execution, input.Path)
	original, err := os.ReadFile(filename)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errorResult(err)
	}
	kind := agenttool.FileChangeAdded
	before := ""
	if err == nil {
		kind = agenttool.FileChangeUpdated
		before = string(original)
	}
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		return errorResult(err)
	}
	if err := os.WriteFile(filename, []byte(input.Content), 0o644); err != nil {
		return errorResult(err)
	}
	return agenttool.ToolResult{
		Content: "Successfully wrote to " + input.Path,
		FileChanges: []agenttool.FileChange{
			newFileChange(input.Path, kind, before, input.Content),
		},
	}
}
