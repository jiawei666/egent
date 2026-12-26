package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jiawei666/egent/application/tool"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// todoUseCases 是清单工具依赖的应用能力。
//
// 工具只把参数解析成条目：清单的写入归轮次编排用例，其他入口改清单也走同一条
// 路径，不存在第二个写仓储的地方。
type todoUseCases interface {
	// Todos 读取会话当前清单。
	Todos(context.Context, string) ([]agentturn.TodoItem, error)
	// ReplaceTodos 整表替换会话清单。
	ReplaceTodos(context.Context, string, []agentturn.TodoItem) error
}

// todoTool 维护会话清单。
type todoTool struct {
	// useCases 提供清单用例。
	useCases todoUseCases
}

// NewTodoTool 创建 todo_write 工具。
func NewTodoTool(useCases todoUseCases) (tool.Tool, error) {
	if useCases == nil {
		return nil, fmt.Errorf("tools: todo use cases are required")
	}
	return &todoTool{useCases: useCases}, nil
}

// Definition 返回 todo_write 的工具描述。
//
// 只写机制：什么动作、参数怎么用。什么时候该写清单、一轮里该保持什么状态，
// 属于使用建议，统一写在系统指令的 Tool use 里。
func (t *todoTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name: "todo_write",
		Description: "Record the current round's task list. Every call replaces the whole " +
			"list, so send the complete list each time.",
		InputSchema: objectSchema(map[string]any{
			"todos": map[string]any{
				"type": "array",
				"description": fmt.Sprintf(
					"The complete task list, replacing any previous one. At most %d items.",
					agentturn.MaxTodoItems,
				),
				"maxItems": agentturn.MaxTodoItems,
				"items": map[string]any{
					"type":                 "object",
					"properties":           todoItemProperties(),
					"required":             []string{"text", "status"},
					"additionalProperties": false,
				},
			},
		}, "todos"),
	}
}

// todoItemProperties 返回一条任务的属性 schema。
//
// 校验器里的被拒条件要在这里再说一遍：模型只看得到 schema，看不到
// 清单校验，条数上限用关键字表达，跨条目约束只能写成文字。
func todoItemProperties() map[string]any {
	return map[string]any{
		"text": map[string]any{
			"type":        "string",
			"description": "One task, phrased as a short action. Texts must be unique.",
		},
		"status": map[string]any{
			"type": "string",
			"description": agentturn.TodoStatusChoices() + "; at most one item may be " +
				string(agentturn.TodoInProgress) + ".",
			"enum": []string{
				string(agentturn.TodoPending),
				string(agentturn.TodoInProgress),
				string(agentturn.TodoDone),
			},
		},
	}
}

// IsConcurrencySafe 报告写操作必须独占。
func (t *todoTool) IsConcurrencySafe(json.RawMessage) bool {
	return false
}

// Execute 整表替换会话清单。
func (t *todoTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	if execution.SessionID == "" {
		return agenttool.ToolResult{
			Content: "todo_write requires a session",
			IsError: true,
		}
	}
	if execution.IsSubagent {
		return agenttool.ToolResult{
			Content: "todo_write is available to the main agent only",
			IsError: true,
		}
	}
	var input struct {
		// Todos 是整表替换后的清单。
		Todos []agentturn.TodoItem `json:"todos"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return agenttool.ToolResult{
			Content: fmt.Sprintf("todo_write arguments are invalid: %v", err),
			IsError: true,
		}
	}
	items, err := agentturn.NormalizeTodos(input.Todos)
	if err != nil {
		return agenttool.ToolResult{
			Content: fmt.Sprintf("todos are invalid: %v", err),
			IsError: true,
		}
	}
	if err := t.useCases.ReplaceTodos(ctx, execution.SessionID, items); err != nil {
		return agenttool.ToolResult{
			Content: fmt.Sprintf("save todos: %v", err),
			IsError: true,
		}
	}
	return agenttool.ToolResult{Content: todoSummary(items)}
}

// todoSummary 返回给模型的固定形状确认。
//
// 不回整份清单：整份清单在模型的调用参数里已经有了，重复回填只是白花 token。
func todoSummary(items []agentturn.TodoItem) string {
	counts := map[agentturn.TodoStatus]int{}
	for _, item := range items {
		counts[item.Status]++
	}
	return fmt.Sprintf(
		"Updated todo list: %d %s, %d %s, %d %s.",
		counts[agentturn.TodoPending], agentturn.TodoPending,
		counts[agentturn.TodoInProgress], agentturn.TodoInProgress,
		counts[agentturn.TodoDone], agentturn.TodoDone,
	)
}
