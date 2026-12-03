package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// findTool 按 glob 查找文件和目录。
type findTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
}

// findInput 是 find 工具的参数。
type findInput struct {
	// Pattern 是相对于搜索目录的 glob 模式。
	Pattern string `json:"pattern"`
	// Path 是搜索起始路径。
	Path string `json:"path"`
	// Limit 是最多返回的结果数。
	Limit int `json:"limit"`
}

// Definition 返回 find 工具的描述和参数 schema。
func (t *findTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "find",
		Description: "Find files and directories by glob and return paths relative to the search directory. Respects the root .gitignore.",
		InputSchema: objectSchema(map[string]any{
			"pattern": stringProperty("Glob pattern relative to the search directory, for example *.go or src/**/*.ts."),
			"path":    stringProperty("Directory to search. Defaults to the working directory."),
			"limit":   integerProperty("Maximum number of results. Defaults to 1000.", 1),
		}, "pattern"),
	}
}

// Execute 遍历搜索路径，过滤 .gitignore 并返回排序后的相对路径。
func (t *findTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input findInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if input.Pattern == "" {
		return errorf("pattern is required")
	}
	if input.Limit == 0 {
		input.Limit = 1000
	}
	if input.Limit < 1 {
		return errorf("limit must be at least 1")
	}

	searchPath := t.rootFor(execution)
	if input.Path != "" {
		searchPath = t.path(execution, input.Path)
	}
	info, err := os.Stat(searchPath)
	if err != nil {
		return errorResult(err)
	}

	filter := newPathFilter(t.rootFor(execution))
	results := make([]string, 0)
	limitReached := false

	if !info.IsDir() {
		relative := filepath.Base(searchPath)
		if filter.ignored(searchPath, false) {
			return domain.ToolResult{Content: "No files found matching pattern"}
		}
		if matchPathGlob(input.Pattern, relative) {
			results = append(results, relative)
		}
	} else {
		err = filepath.WalkDir(searchPath, func(filename string, entry os.DirEntry, err error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err != nil {
				return err
			}
			if filename != searchPath && filter.ignored(filename, entry.IsDir()) {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}

			relative, err := filepath.Rel(searchPath, filename)
			if err != nil {
				return err
			}
			if relative == "." {
				return nil
			}
			if !matchPathGlob(input.Pattern, relative) {
				return nil
			}
			results = append(results, filepath.ToSlash(relative))
			if len(results) >= input.Limit {
				limitReached = true
				return filepath.SkipAll
			}
			return nil
		})
		if err != nil {
			return errorResult(err)
		}
	}

	if len(results) == 0 {
		return domain.ToolResult{Content: "No files found matching pattern"}
	}
	sort.Strings(results)

	content, truncated := truncateHead(strings.Join(results, "\n"), defaultMaxLines, defaultMaxBytes)
	if limitReached {
		content += fmt.Sprintf("\n\n[%d result limit reached. Use limit=%d for more, or refine the pattern.]",
			input.Limit, input.Limit*2)
	}
	if truncated {
		content += fmt.Sprintf("\n\n[%s output limit reached.]", formatSize(defaultMaxBytes))
	}
	return domain.ToolResult{Content: content}
}

// IsConcurrencySafe 报告只读文件查找可以与其他工具并发。
func (t *findTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}
