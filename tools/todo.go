package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain"
)

// maxTodoItems 是清单条数上限。
//
// 清单是"这一轮要做的事"，不是项目档案：条目越多越容易和实际偏离，界面也
// 放不下——固定栏只给清单 5 行窗口。
const maxTodoItems = 8

// todoTool 维护会话清单。
type todoTool struct {
	// repo 持久化每个会话最多一份清单。
	repo domain.TodoRepository
}

// NewTodoTool 创建 todo_write 工具。
func NewTodoTool(repo domain.TodoRepository) (domain.Tool, error) {
	if repo == nil {
		return nil, fmt.Errorf("tools: todo repository is required")
	}
	return &todoTool{repo: repo}, nil
}

// Definition 返回 todo_write 的工具描述。
//
// 只写机制：什么动作、参数怎么用。什么时候该写清单、一轮里该保持什么状态，
// 属于使用建议，统一写在系统指令的 Tool use 里。
func (t *todoTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "todo_write",
		Description: "Record the current round's task list. Every call replaces the whole " +
			"list, so send the complete list each time.",
		InputSchema: objectSchema(map[string]any{
			"todos": map[string]any{
				"type": "array",
				"description": fmt.Sprintf(
					"The complete task list, replacing any previous one. At most %d items.",
					maxTodoItems,
				),
				"maxItems": maxTodoItems,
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
// parseTodoItems，条数上限用关键字表达，跨条目约束只能写成文字。
func todoItemProperties() map[string]any {
	return map[string]any{
		"text": map[string]any{
			"type":        "string",
			"description": "One task, phrased as a short action. Texts must be unique.",
		},
		"status": map[string]any{
			"type": "string",
			"description": statusChoices() + "; at most one item may be " +
				string(domain.StepInProgress) + ".",
			"enum": []string{
				string(domain.StepPending),
				string(domain.StepInProgress),
				string(domain.StepDone),
			},
		},
	}
}

// statusChoices 返回状态取值的人话列表。
//
// schema 的 enum、属性描述和错误文案共用它：状态名改一处就全跟着改，否则
// 模型看到的取值和拒绝提示会互相矛盾。
func statusChoices() string {
	return fmt.Sprintf(
		"%s, %s or %s",
		domain.StepPending,
		domain.StepInProgress,
		domain.StepDone,
	)
}

// IsConcurrencySafe 报告写操作必须独占。
func (t *todoTool) IsConcurrencySafe(json.RawMessage) bool {
	return false
}

// todoItemInput 是模型提交的一条任务。
type todoItemInput struct {
	// Text 是任务描述。
	Text string `json:"text"`
	// Status 是任务状态。
	Status string `json:"status"`
}

// Execute 整表替换会话清单。
func (t *todoTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	if execution.SessionID == "" {
		return domain.ToolResult{
			Content: "todo_write requires a session",
			IsError: true,
		}
	}
	if execution.AgentType == domain.AgentTypeSub {
		return domain.ToolResult{
			Content: "todo_write is available to the main agent only",
			IsError: true,
		}
	}
	var input struct {
		// Todos 是整表替换后的清单。
		Todos []todoItemInput `json:"todos"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{
			Content: fmt.Sprintf("todo_write arguments are invalid: %v", err),
			IsError: true,
		}
	}
	items, err := parseTodoItems(input.Todos)
	if err != nil {
		return domain.ToolResult{
			Content: fmt.Sprintf("todos are invalid: %v", err),
			IsError: true,
		}
	}
	if err := t.repo.Save(ctx, domain.SessionTodos{
		SessionID: execution.SessionID,
		Items:     items,
		UpdatedAt: time.Now(),
	}); err != nil {
		return domain.ToolResult{
			Content: fmt.Sprintf("save todos: %v", err),
			IsError: true,
		}
	}
	return domain.ToolResult{Content: todoSummary(items)}
}

// parseTodoItems 校验并转换模型提交的清单。
//
// 空文本、重复内容和超过一个 in_progress 都会被拒：清单要能当作"这一步在做什么"
// 的唯一答案，两个进行中等于没有答案。
func parseTodoItems(inputs []todoItemInput) ([]domain.TodoItem, error) {
	if len(inputs) > maxTodoItems {
		return nil, fmt.Errorf("at most %d items are allowed, got %d", maxTodoItems, len(inputs))
	}
	items := make([]domain.TodoItem, 0, len(inputs))
	seen := make(map[string]struct{}, len(inputs))
	inProgress := 0
	for _, input := range inputs {
		text := strings.TrimSpace(input.Text)
		if text == "" {
			return nil, fmt.Errorf("every item needs non-empty text")
		}
		if _, ok := seen[text]; ok {
			return nil, fmt.Errorf("duplicate item %q", text)
		}
		seen[text] = struct{}{}
		status := domain.StepStatus(strings.TrimSpace(input.Status))
		switch status {
		case domain.StepPending, domain.StepInProgress, domain.StepDone:
		default:
			return nil, fmt.Errorf(
				"item %q has unknown status %q; use %s",
				text,
				input.Status,
				statusChoices(),
			)
		}
		if status == domain.StepInProgress {
			inProgress++
		}
		items = append(items, domain.TodoItem{Text: text, Status: status})
	}
	if inProgress > 1 {
		return nil, fmt.Errorf(
			"at most one item may be %s, got %d",
			domain.StepInProgress,
			inProgress,
		)
	}
	return items, nil
}

// todoSummary 返回给模型的固定形状确认。
//
// 不回整份清单：整份清单在模型的调用参数里已经有了，重复回填只是白花 token。
func todoSummary(items []domain.TodoItem) string {
	counts := map[domain.StepStatus]int{}
	for _, item := range items {
		counts[item.Status]++
	}
	return fmt.Sprintf(
		"Updated todo list: %d %s, %d %s, %d %s.",
		counts[domain.StepPending], domain.StepPending,
		counts[domain.StepInProgress], domain.StepInProgress,
		counts[domain.StepDone], domain.StepDone,
	)
}
