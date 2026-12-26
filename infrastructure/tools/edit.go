package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/jiawei666/egent/application/tool"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
)

// editTool 通过精确文本替换修改现有文件。
type editTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
}

// editInput 是 edit 工具的参数。
type editInput struct {
	// Path 是要编辑的文件路径。
	Path string `json:"path"`
	// Edits 是要在原始文件上执行的精确替换列表。
	Edits []editReplacement `json:"edits"`
}

// editReplacement 描述一次精确文本替换。
type editReplacement struct {
	// OldText 是原文件中必须唯一出现的待替换文本。
	OldText string `json:"oldText"`
	// NewText 是替换后的文本。
	NewText string `json:"newText"`
}

// textEdit 保存解析后替换区间及替换文本。
type textEdit struct {
	// start 是替换区间在原文件中的起始字节偏移。
	start int
	// end 是替换区间的结束字节偏移。
	end int
	// value 是写入该区间的替换文本。
	value string
}

// Definition 返回 edit 工具的描述和参数 schema。
func (t *editTool) Definition() agenttool.ToolDefinition {
	replacementSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"oldText": stringProperty("Exact text to replace. It must occur exactly once in the original file."),
			"newText": stringProperty("Replacement text."),
		},
		"required":             []string{"oldText", "newText"},
		"additionalProperties": false,
	}
	return agenttool.ToolDefinition{
		Name: "edit",
		Description: "Edit one existing file with exact text replacements. Every oldText must match exactly once " +
			"in the original file. Multiple non-overlapping edits may be submitted in one call.",
		InputSchema: objectSchema(map[string]any{
			"path": stringProperty("Path to the existing file to edit."),
			"edits": map[string]any{
				"type":        "array",
				"description": "Non-overlapping exact replacements matched against the original file.",
				"minItems":    1,
				"items":       replacementSchema,
			},
		}, "path", "edits"),
	}
}

// IsConcurrencySafe 报告文件编辑会写入共享文件，因此必须独占执行。
func (t *editTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return false
}

// Execute 校验唯一且不重叠的替换区间，然后原子写回文件。
func (t *editTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	if err := ctx.Err(); err != nil {
		return errorResult(err)
	}
	var input editInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if input.Path == "" {
		return errorf("path is required")
	}
	if len(input.Edits) == 0 {
		return errorf("edits must contain at least one replacement")
	}

	filename := t.path(execution, input.Path)
	data, err := os.ReadFile(filename)
	if err != nil {
		return errorResult(err)
	}
	original := string(data)
	edits := make([]textEdit, 0, len(input.Edits))

	for index, replacement := range input.Edits {
		if replacement.OldText == "" {
			return errorf("edits[%d].oldText must not be empty", index)
		}
		first := strings.Index(original, replacement.OldText)
		if first < 0 {
			return errorf("edits[%d].oldText was not found in %s", index, input.Path)
		}
		if strings.Contains(original[first+1:], replacement.OldText) {
			return errorf("edits[%d].oldText is not unique in %s", index, input.Path)
		}
		edits = append(edits, textEdit{
			start: first,
			end:   first + len(replacement.OldText),
			value: replacement.NewText,
		})
	}

	sort.Slice(edits, func(i, j int) bool {
		return edits[i].start < edits[j].start
	})
	for index := 1; index < len(edits); index++ {
		if edits[index].start < edits[index-1].end {
			return errorf("edit replacements overlap")
		}
	}

	updated := original
	for index := len(edits) - 1; index >= 0; index-- {
		edit := edits[index]
		updated = updated[:edit.start] + edit.value + updated[edit.end:]
	}

	info, err := os.Stat(filename)
	if err != nil {
		return errorResult(err)
	}
	if err := writeFileAtomic(filename, []byte(updated), info.Mode().Perm()); err != nil {
		return errorResult(err)
	}

	return agenttool.ToolResult{
		Content: fmt.Sprintf("Successfully replaced %d block(s) in %s.", len(edits), input.Path),
		FileChanges: []agenttool.FileChange{
			newFileChange(input.Path, agenttool.FileChangeUpdated, original, updated),
		},
	}
}
