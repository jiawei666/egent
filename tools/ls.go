package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// lsTool 列出目录的直接子项。
type lsTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
}

// lsInput 是 ls 工具的参数。
type lsInput struct {
	// Path 是要列出的目录。
	Path string `json:"path"`
	// Limit 是最多返回的目录项数量。
	Limit int `json:"limit"`
}

// Definition 返回 ls 工具的描述和参数 schema。
func (t *lsTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "ls",
		Description: "List the immediate contents of one directory. Entries are sorted and directories have a trailing slash.",
		InputSchema: objectSchema(map[string]any{
			"path":  stringProperty("Directory to list. Defaults to the working directory."),
			"limit": integerProperty("Maximum number of entries. Defaults to 500.", 1),
		}),
	}
}

// Execute 排序并列出目录的直接子项，目录名以斜杠结尾。
func (t *lsTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	if err := ctx.Err(); err != nil {
		return errorResult(err)
	}
	var input lsInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if input.Limit == 0 {
		input.Limit = 500
	}
	if input.Limit < 1 {
		return errorf("limit must be at least 1")
	}

	directory := t.rootFor(execution)
	if input.Path != "" {
		directory = t.path(execution, input.Path)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return errorResult(err)
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})

	limitReached := len(entries) > input.Limit
	if limitReached {
		entries = entries[:input.Limit]
	}
	if len(entries) == 0 {
		return domain.ToolResult{Content: "(empty directory)"}
	}

	output := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		isDirectory := entry.IsDir()
		if !isDirectory && entry.Type()&os.ModeSymlink != 0 {
			info, statErr := os.Stat(directory + string(os.PathSeparator) + entry.Name())
			if statErr == nil {
				isDirectory = info.IsDir()
			}
		}
		if isDirectory {
			name += "/"
		}
		output = append(output, name)
	}
	content, truncated := truncateHead(strings.Join(output, "\n"), defaultMaxLines, defaultMaxBytes)
	if limitReached {
		content += fmt.Sprintf("\n\n[%d entry limit reached. Use limit=%d for more.]",
			input.Limit, input.Limit*2)
	}
	if truncated {
		content += fmt.Sprintf("\n\n[%s output limit reached.]", formatSize(defaultMaxBytes))
	}
	return domain.ToolResult{Content: content}
}

// IsConcurrencySafe 报告只读目录列举可以与其他工具并发。
func (t *lsTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}
