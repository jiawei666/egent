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

type editTool struct {
	baseTool
}

type editInput struct {
	Path  string            `json:"path"`
	Edits []editReplacement `json:"edits"`
}

type editReplacement struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

type textEdit struct {
	start int
	end   int
	value string
}

func (t *editTool) Definition() domain.ToolDefinition {
	replacementSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"oldText": stringProperty("Exact text to replace. It must occur exactly once in the original file."),
			"newText": stringProperty("Replacement text."),
		},
		"required":             []string{"oldText", "newText"},
		"additionalProperties": false,
	}
	return domain.ToolDefinition{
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

func (t *editTool) Execute(ctx context.Context, arguments json.RawMessage) domain.ToolResult {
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

	filename := t.path(input.Path)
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

	return domain.ToolResult{
		Content: fmt.Sprintf("Successfully replaced %d block(s) in %s.", len(edits), input.Path),
	}
}
