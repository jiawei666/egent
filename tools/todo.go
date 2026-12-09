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
// 行为要求在描述里，而不是在轮次提示词里：描述每一步的请求都会带上，
// 提示词只在轮次开头出现一次。
func (t *todoTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "todo_write",
		Description: "Record this round's task list to plan multi-step work and show progress; " +
			"skip it for a single-step task. Write the list before you start, keep exactly one " +
			"item doing while work remains, and mark each item done as soon as it is finished. " +
			"Every call replaces the whole list, and the list is cleared when the next turn starts.",
		InputSchema: objectSchema(map[string]any{
			"todos": map[string]any{
				"type":        "array",
				"description": "The complete task list, replacing any previous one.",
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
func todoItemProperties() map[string]any {
	return map[string]any{
		"text": map[string]any{
			"type":        "string",
			"description": "One task, phrased as a short action.",
		},
		"status": map[string]any{
			"type":        "string",
			"description": "pending, doing or done.",
			"enum":        []string{string(domain.StepPending), string(domain.StepDoing), string(domain.StepDone)},
		},
	}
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
// 空文本、重复内容和超过一个 doing 都会被拒：清单要能当作"这一步在做什么"
// 的唯一答案，两个进行中等于没有答案。
func parseTodoItems(inputs []todoItemInput) ([]domain.TodoItem, error) {
	if len(inputs) > maxTodoItems {
		return nil, fmt.Errorf("at most %d items are allowed, got %d", maxTodoItems, len(inputs))
	}
	items := make([]domain.TodoItem, 0, len(inputs))
	seen := make(map[string]struct{}, len(inputs))
	doing := 0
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
		case domain.StepPending, domain.StepDoing, domain.StepDone:
		default:
			return nil, fmt.Errorf(
				"item %q has unknown status %q; use pending, doing or done",
				text,
				input.Status,
			)
		}
		if status == domain.StepDoing {
			doing++
		}
		items = append(items, domain.TodoItem{Text: text, Status: status})
	}
	if doing > 1 {
		return nil, fmt.Errorf("at most one item may be doing, got %d", doing)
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
		"Updated todo list: %d pending, %d doing, %d done.",
		counts[domain.StepPending],
		counts[domain.StepDoing],
		counts[domain.StepDone],
	)
}
