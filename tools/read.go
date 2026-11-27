package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// readTool 按行读取 UTF-8 文本文件。
type readTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
}

// readInput 是 read 工具的参数。
type readInput struct {
	// Path 是要读取的文件路径。
	Path string `json:"path"`
	// Offset 是开始读取的行号，从 1 开始。
	Offset int `json:"offset"`
	// Limit 是最多读取的行数。
	Limit int `json:"limit"`
}

// Definition 返回 read 工具的描述和参数 schema。
func (t *readTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "read",
		Description: "Read a UTF-8 text file. Use offset and limit to read a large file in sections. " +
			"Output is limited to 2000 lines or 50KB, whichever is reached first.",
		InputSchema: objectSchema(map[string]any{
			"path":   stringProperty("Path to the file to read, relative to the working directory or absolute."),
			"offset": integerProperty("One-based line number to start reading from. Defaults to 1.", 1),
			"limit":  integerProperty("Maximum number of lines to read.", 1),
		}, "path"),
	}
}

// Execute 逐行读取指定范围，并限制总行数与总字节数。
func (t *readTool) Execute(
	ctx context.Context,
	_ domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input readInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if input.Path == "" {
		return errorf("path is required")
	}
	if input.Offset == 0 {
		input.Offset = 1
	}
	if input.Offset < 1 {
		return errorf("offset must be at least 1")
	}
	if input.Limit < 0 {
		return errorf("limit must be at least 1")
	}

	file, err := os.Open(t.path(input.Path))
	if err != nil {
		return errorResult(err)
	}
	defer file.Close()

	reader := bufio.NewReaderSize(file, 64*1024)
	output := strings.Builder{}
	lineNumber := 0
	selectedLines := 0
	selectedBytes := 0
	hasMore := false
	truncatedBy := ""
	maxLines := defaultMaxLines
	if input.Limit > 0 && input.Limit < maxLines {
		maxLines = input.Limit
	}

	for {
		if err := ctx.Err(); err != nil {
			return errorResult(err)
		}
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			lineNumber++
			line = strings.TrimSuffix(line, "\n")

			if lineNumber >= input.Offset {
				if selectedLines >= maxLines {
					hasMore = true
					break
				}
				lineBytes := len(line)
				if selectedLines > 0 {
					lineBytes++
				}
				if selectedBytes+lineBytes > defaultMaxBytes {
					hasMore = true
					truncatedBy = "bytes"
					break
				}
				if selectedLines > 0 {
					output.WriteByte('\n')
					selectedBytes++
				}
				output.WriteString(line)
				selectedBytes += len(line)
				selectedLines++
			}
		}

		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return errorResult(readErr)
		}
	}

	if lineNumber < input.Offset && !(lineNumber == 0 && input.Offset == 1) {
		return errorf("offset %d is beyond end of file (%d lines total)", input.Offset, lineNumber)
	}

	content := output.String()
	if hasMore {
		nextOffset := input.Offset + selectedLines
		switch truncatedBy {
		case "bytes":
			content += fmt.Sprintf("\n\n[%s limit reached. Use offset=%d to continue.]", formatSize(defaultMaxBytes), nextOffset)
		default:
			content += fmt.Sprintf("\n\n[More lines are available. Use offset=%d to continue.]", nextOffset)
		}
	}
	return domain.ToolResult{Content: content}
}

// IsConcurrencySafe 报告只读文件可以与其他工具并发。
func (t *readTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}
