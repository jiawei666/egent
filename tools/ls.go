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

type lsTool struct {
	baseTool
}

type lsInput struct {
	Path  string `json:"path"`
	Limit int    `json:"limit"`
}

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

func (t *lsTool) Execute(ctx context.Context, arguments json.RawMessage) domain.ToolResult {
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

	directory := t.root
	if input.Path != "" {
		directory = t.path(input.Path)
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
