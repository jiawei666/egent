package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jiawei666/egent/domain"
)

type writeTool struct {
	baseTool
}

type writeInput struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (t *writeTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "write",
		Description: "Create or overwrite one file. Parent directories are created automatically. " +
			"Use edit instead when only part of an existing file should change.",
		InputSchema: objectSchema(map[string]any{
			"path":    stringProperty("Path to the file to write."),
			"content": stringProperty("Complete file content."),
		}, "path", "content"),
	}
}

func (t *writeTool) Execute(ctx context.Context, arguments json.RawMessage) domain.ToolResult {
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

	filename := t.path(input.Path)
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		return errorResult(err)
	}
	if err := os.WriteFile(filename, []byte(input.Content), 0o644); err != nil {
		return errorResult(err)
	}
	return domain.ToolResult{Content: "Successfully wrote to " + input.Path}
}
