package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
)

// fakeTodoRepository 是内存版清单仓储，供工具测试使用。
type fakeTodoRepository struct {
	// todos 按会话保存清单。
	todos map[string]domain.SessionTodos
}

// Get 读取会话清单。
func (r *fakeTodoRepository) Get(
	_ context.Context,
	sessionID string,
) (*domain.SessionTodos, error) {
	stored, ok := r.todos[sessionID]
	if !ok {
		return &domain.SessionTodos{SessionID: sessionID}, nil
	}
	return &stored, nil
}

// Save 整表替换会话清单。
func (r *fakeTodoRepository) Save(
	_ context.Context,
	todos domain.SessionTodos,
) error {
	if todos.UpdatedAt.IsZero() {
		todos.UpdatedAt = time.Now()
	}
	r.todos[todos.SessionID] = todos
	return nil
}

// Clear 清空会话清单。
func (r *fakeTodoRepository) Clear(_ context.Context, sessionID string) error {
	delete(r.todos, sessionID)
	return nil
}

// newTodoTestRegistry 创建带内存仓储的清单工具注册表。
func newTodoTestRegistry(t *testing.T) (*domain.ToolRegistry, *fakeTodoRepository) {
	t.Helper()
	repo := &fakeTodoRepository{todos: make(map[string]domain.SessionTodos)}
	tool, err := NewTodoTool(repo)
	if err != nil {
		t.Fatalf("NewTodoTool() error = %v", err)
	}
	registry, err := domain.NewToolRegistry(tool)
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	return registry, repo
}

// executeTodoTool 执行清单工具。
func executeTodoTool(
	t *testing.T,
	registry *domain.ToolRegistry,
	execution domain.ToolExecutionContext,
	arguments string,
) domain.ToolResult {
	t.Helper()
	return registry.Execute(
		context.Background(),
		execution,
		"todo_write",
		json.RawMessage(arguments),
	)
}

// TestTodoWriteReplacesWholeList 验证整表替换并回一个固定形状的确认。
func TestTodoWriteReplacesWholeList(t *testing.T) {
	registry, repo := newTodoTestRegistry(t)
	execution := domain.ToolExecutionContext{
		SessionID: "session-1",
		AgentType: domain.AgentTypeMain,
	}

	result := executeTodoTool(t, registry, execution, `{"todos":[
		{"text":"读 handler","status":"done"},
		{"text":"补用例","status":"doing"}
	]}`)
	if result.IsError {
		t.Fatalf("todo_write = %q", result.Content)
	}
	if result.Content != "Updated todo list: 0 pending, 1 doing, 1 done." {
		t.Fatalf("todo_write = %q, want the fixed confirmation", result.Content)
	}
	if got := len(repo.todos["session-1"].Items); got != 2 {
		t.Fatalf("stored items = %d, want 2", got)
	}

	// 第二次调用整表替换：旧条目不会残留。
	result = executeTodoTool(t, registry, execution, `{"todos":[{"text":"跑 go test","status":"doing"}]}`)
	if result.IsError {
		t.Fatalf("second todo_write = %q", result.Content)
	}
	items := repo.todos["session-1"].Items
	if len(items) != 1 || items[0].Text != "跑 go test" {
		t.Fatalf("stored items = %+v, want the replacement list", items)
	}
}

// TestTodoWriteRejectsBadInput 验证空文本、重复、超限和多进行中都被拒绝。
func TestTodoWriteRejectsBadInput(t *testing.T) {
	registry, _ := newTodoTestRegistry(t)
	execution := domain.ToolExecutionContext{
		SessionID: "session-1",
		AgentType: domain.AgentTypeMain,
	}
	cases := []struct {
		name      string
		arguments string
		want      string
	}{
		{"empty text", `{"todos":[{"text":" ","status":"pending"}]}`, "non-empty text"},
		{"duplicate", `{"todos":[{"text":"a","status":"pending"},{"text":"a","status":"done"}]}`, "duplicate"},
		{
			"too many",
			`{"todos":[{"text":"a","status":"pending"},{"text":"b","status":"pending"},` +
				`{"text":"c","status":"pending"},{"text":"d","status":"pending"},` +
				`{"text":"e","status":"pending"},{"text":"f","status":"pending"},` +
				`{"text":"g","status":"pending"},{"text":"h","status":"pending"},` +
				`{"text":"i","status":"pending"}]}`,
			"at most 8 items",
		},
		{"two doing", `{"todos":[{"text":"a","status":"doing"},{"text":"b","status":"doing"}]}`, "at most one item may be doing"},
		{"unknown status", `{"todos":[{"text":"a","status":"finished"}]}`, "pending, doing or done"},
	}
	for _, item := range cases {
		result := executeTodoTool(t, registry, execution, item.arguments)
		if !result.IsError || !strings.Contains(result.Content, item.want) {
			t.Fatalf("%s: todo_write = %q, want %q", item.name, result.Content, item.want)
		}
	}
}

// TestTodoWriteRejectsSubagent 验证子 Agent 不能写会话清单。
func TestTodoWriteRejectsSubagent(t *testing.T) {
	registry, _ := newTodoTestRegistry(t)
	result := executeTodoTool(t, registry, domain.ToolExecutionContext{
		SessionID: "session-1",
		AgentType: domain.AgentTypeSub,
	}, `{"todos":[{"text":"a","status":"pending"}]}`)
	if !result.IsError || !strings.Contains(result.Content, "main agent") {
		t.Fatalf("todo_write(subagent) = %q, want main-agent rejection", result.Content)
	}
}

// TestTodoWriteDefinitionStaysMechanical 验证描述只讲机制：什么时候该写清单、
// 一轮里保持什么状态属于使用建议，统一写在系统指令的 Tool use 里。
func TestTodoWriteDefinitionStaysMechanical(t *testing.T) {
	registry, _ := newTodoTestRegistry(t)
	definitions := registry.Definitions()
	if len(definitions) != 1 {
		t.Fatalf("definitions = %d, want 1", len(definitions))
	}
	description := definitions[0].Description
	if !strings.Contains(description, "replaces the whole list") {
		t.Fatalf("todo_write description lost its mechanism:\n%s", description)
	}
	for _, advice := range []string{
		"single-step",
		"exactly one item doing",
		"before you start",
		"cleared when the next turn starts",
	} {
		if strings.Contains(description, advice) {
			t.Fatalf("todo_write description duplicates prompt advice %q:\n%s", advice, description)
		}
	}
}
