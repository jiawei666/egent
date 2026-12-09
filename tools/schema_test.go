package tools

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestBuiltinToolSchemasUseArrayRequired 校验内置工具 schema 里的 required 都是字符串数组。
// OpenAI Responses 接口严格校验工具 schema，属性内出现布尔的 required 会让整个请求
// 返回 400 invalid_function_parameters。
func TestBuiltinToolSchemasUseArrayRequired(t *testing.T) {
	registry, err := New()
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	definitions := registry.Definitions()

	goalTools, err := NewGoalTools(&fakeGoalRepository{goals: make(map[string]domain.Goal)})
	if err != nil {
		t.Fatalf("NewGoalTools() error = %v", err)
	}
	todoTool, err := NewTodoTool(&fakeTodoRepository{todos: make(map[string]domain.SessionTodos)})
	if err != nil {
		t.Fatalf("NewTodoTool() error = %v", err)
	}
	for _, tool := range append(goalTools, todoTool) {
		definitions = append(definitions, tool.Definition())
	}

	for _, definition := range definitions {
		var schema any
		if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
			t.Fatalf("%s schema is not JSON: %v", definition.Name, err)
		}
		assertArrayRequired(t, definition.Name, definition.Name, schema)
	}
}

// assertArrayRequired 递归检查 schema 中每个 required 关键字都是字符串数组。
func assertArrayRequired(t *testing.T, toolName string, path string, value any) {
	t.Helper()
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			childPath := fmt.Sprintf("%s.%s", path, key)
			if key != "required" {
				assertArrayRequired(t, toolName, childPath, child)
				continue
			}
			list, ok := child.([]any)
			if !ok {
				t.Fatalf("%s: %s must be an array, got %T", toolName, childPath, child)
			}
			for index, item := range list {
				if _, ok := item.(string); !ok {
					t.Fatalf("%s: %s[%d] must be a string, got %T",
						toolName, childPath, index, item)
				}
			}
		}
	case []any:
		for index, child := range node {
			assertArrayRequired(t, toolName, fmt.Sprintf("%s[%d]", path, index), child)
		}
	}
}
