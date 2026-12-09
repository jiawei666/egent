package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// sessionTestTool 是会话 Agent 与工具恢复测试使用的固定工具。
type sessionTestTool struct {
	// name 是工具名称。
	name string
}

// Definition 返回固定工具描述。
func (t sessionTestTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        t.name,
		Description: "session test tool",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}
}

// Execute 返回固定成功结果。
func (t sessionTestTool) Execute(
	context.Context,
	domain.ToolExecutionContext,
	json.RawMessage,
) domain.ToolResult {
	return domain.ToolResult{Content: "ok"}
}

// IsConcurrencySafe 报告测试工具可以并发执行。
func (t sessionTestTool) IsConcurrencySafe(json.RawMessage) bool {
	return true
}

// newSessionTestRegistry 创建指定名称顺序的测试工具注册表。
func newSessionTestRegistry(t *testing.T, names ...string) *domain.ToolRegistry {
	t.Helper()
	tools := make([]domain.Tool, 0, len(names))
	for _, name := range names {
		tools = append(tools, sessionTestTool{name: name})
	}
	registry, err := domain.NewToolRegistry(tools...)
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	return registry
}

// newSessionTestAgent 创建带指定工具注册表的测试 Agent。
func newSessionTestAgent(
	t *testing.T,
	model domain.LLM,
	tools *domain.ToolRegistry,
) *agent.ReActAgent {
	t.Helper()
	testAgent, err := agent.NewReActAgent(agent.ReActConfig{
		Model:          model,
		Tools:          tools,
		ContextManager: newRuntimeContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	return testAgent
}

// newSessionHistoryLLM 创建不会阻塞的请求记录模型。
func newSessionHistoryLLM() *historyLLM {
	release := make(chan struct{})
	close(release)
	return &historyLLM{
		started: make(chan struct{}),
		release: release,
	}
}

// toolNames 返回工具定义中的名称顺序。
func toolNames(definitions []domain.ToolDefinition) []string {
	names := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		names = append(names, definition.Name)
	}
	return names
}

// TestSessionRestoresPersistedAgentAndTools 验证会话恢复时优先使用持久化的
// Agent 类型和工具引用，而不是调用方传入的 Agent 类型。
func TestSessionRestoresPersistedAgentAndTools(t *testing.T) {
	repository := &fakeSessionRepository{}
	mainModel := newSessionHistoryLLM()
	childModel := newSessionHistoryLLM()
	mainTools := newSessionTestRegistry(t, "main_only", "subagent")
	childTools := newSessionTestRegistry(t, "read", "grep")

	registerAgents := func(manager *Manager) {
		t.Helper()
		registrations := []AgentRegistration{
			{
				Type:  domain.AgentTypeMain,
				Agent: newSessionTestAgent(t, mainModel, mainTools),
				Tools: mainTools,
				NewAgent: func(tools *domain.ToolRegistry) (agent.Agent, error) {
					return newSessionTestAgent(t, mainModel, tools), nil
				},
			},
			{
				Type:  domain.AgentTypeSub,
				Agent: newSessionTestAgent(t, childModel, childTools),
				Tools: childTools,
				NewAgent: func(tools *domain.ToolRegistry) (agent.Agent, error) {
					return newSessionTestAgent(t, childModel, tools), nil
				},
			},
		}
		for _, registration := range registrations {
			if err := manager.RegisterAgent(registration); err != nil {
				t.Fatalf("RegisterAgent(%s) error = %v", registration.Type, err)
			}
		}
	}

	first := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	registerAgents(first)
	created, err := first.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "session-child",
		AgentType: domain.AgentTypeSub,
	})
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	if len(created.ToolRefs) != 2 ||
		created.ToolRefs[0].Name != "read" ||
		created.ToolRefs[1].Name != "grep" {
		t.Fatalf("created tool refs = %#v, want read,grep", created.ToolRefs)
	}

	restarted := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	registerAgents(restarted)
	handle, err := restarted.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-child",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("resume")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	if handle.Info().AgentType != domain.AgentTypeSub {
		t.Fatalf("turn agent type = %q, want sub", handle.Info().AgentType)
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	if len(mainModel.requests) != 0 {
		t.Fatalf("main model requests = %d, want 0", len(mainModel.requests))
	}
	request, ok := childModel.requestAt(0)
	if !ok {
		t.Fatal("child model did not receive a request")
	}
	if got := toolNames(request.Tools); len(got) != 2 || got[0] != "read" || got[1] != "grep" {
		t.Fatalf("restored tools = %#v, want read,grep", got)
	}
}

// TestSessionAgentTypeIsSharedAcrossSessions 验证多个会话可以使用同一个主
// Agent 类型，而不需要按实例名称重复注册。
func TestSessionAgentTypeIsSharedAcrossSessions(t *testing.T) {
	manager := NewManager()
	testAgent := newTestAgent(t)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}

	for _, sessionID := range []string{"session-one", "session-two"} {
		if _, err := manager.CreateSession(
			context.Background(),
			CreateSessionRequest{
				ID:        sessionID,
				AgentType: domain.AgentTypeMain,
			},
		); err != nil {
			t.Fatalf("CreateSession(%s) error = %v", sessionID, err)
		}
		handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
			SessionID: sessionID,
			Input: domain.TurnInput{
				Messages: []domain.Message{userMessage("hello")},
			},
		})
		if err != nil {
			t.Fatalf("StartTurn(%s) error = %v", sessionID, err)
		}
		if handle.Info().AgentType != domain.AgentTypeMain {
			t.Fatalf(
				"%s agent type = %q, want main",
				sessionID,
				handle.Info().AgentType,
			)
		}
		if _, err := handle.Wait(context.Background()); err != nil {
			t.Fatalf("Wait(%s) error = %v", sessionID, err)
		}
	}
}

// TestSessionRestoreSkipsMissingTools 验证工具目录缺失的引用会被跳过，保留其余顺序。
func TestSessionRestoreSkipsMissingTools(t *testing.T) {
	repository := &fakeSessionRepository{
		sessions: map[string]domain.Session{
			"session-child": {
				ID:        "session-child",
				AgentType: domain.AgentTypeSub,
				ToolRefs: []domain.ToolRef{
					{Name: "read", Kind: domain.ToolKindFunction},
					{Name: "missing", Kind: domain.ToolKindFunction},
					{Name: "grep", Kind: domain.ToolKindFunction},
				},
			},
		},
	}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	model := newSessionHistoryLLM()
	tools := newSessionTestRegistry(t, "read", "grep")
	testAgent := newSessionTestAgent(t, model, tools)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: testAgent,
		Tools: tools,
		NewAgent: func(registry *domain.ToolRegistry) (agent.Agent, error) {
			return newSessionTestAgent(t, model, registry), nil
		},
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-child",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("restore")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	request, ok := model.requestAt(0)
	if !ok {
		t.Fatal("model did not receive a request")
	}
	if got := toolNames(request.Tools); len(got) != 2 || got[0] != "read" || got[1] != "grep" {
		t.Fatalf("restored tools = %#v, want read,grep", got)
	}
}

// TestSessionRestoresExplicitEmptyTools 验证已初始化但为空的工具集合不会在
// 恢复时重新补回 Agent 默认工具。
func TestSessionRestoresExplicitEmptyTools(t *testing.T) {
	repository := &fakeSessionRepository{
		sessions: map[string]domain.Session{
			"session-child": {
				ID:        "session-child",
				AgentType: domain.AgentTypeSub,
				ToolRefs:  []domain.ToolRef{},
			},
		},
	}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	model := newSessionHistoryLLM()
	tools := newSessionTestRegistry(t, "read")
	testAgent := newSessionTestAgent(t, model, tools)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: testAgent,
		Tools: tools,
		NewAgent: func(registry *domain.ToolRegistry) (agent.Agent, error) {
			return newSessionTestAgent(t, model, registry), nil
		},
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-child",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("restore")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	request, ok := model.requestAt(0)
	if !ok {
		t.Fatal("model did not receive a request")
	}
	if got := toolNames(request.Tools); len(got) != 0 {
		t.Fatalf("restored tools = %#v, want empty", got)
	}
}

// TestSessionRestoreRequiresFactory 验证已保存工具引用的会话不能在没有
// Agent 工厂时静默退回默认工具集合。
func TestSessionRestoreRequiresFactory(t *testing.T) {
	manager := NewManager()
	model := newSessionHistoryLLM()
	tools := newSessionTestRegistry(t, "read")
	testAgent := newSessionTestAgent(t, model, tools)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: testAgent,
		Tools: tools,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}

	if _, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "session-child",
		AgentType: domain.AgentTypeSub,
	}); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	_, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-child",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("restore")},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "without a factory") {
		t.Fatalf("StartTurn() error = %v, want missing factory error", err)
	}
}

// TestCreateSessionRequiresAgent 验证新建会话必须绑定 Agent 类型。
func TestCreateSessionRequiresAgent(t *testing.T) {
	manager := NewManager()
	if _, err := manager.CreateSession(
		context.Background(),
		CreateSessionRequest{ID: "session-without-agent"},
	); err == nil || !strings.Contains(err.Error(), "agent type is required") {
		t.Fatalf("CreateSession() error = %v, want agent type error", err)
	}
}

// TestCreateSessionRejectsUnknownAgentType 验证新会话不会绑定未注册的 Agent
// 类型并保存空工具快照。
func TestCreateSessionRejectsUnknownAgentType(t *testing.T) {
	manager := NewManager()
	_, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "session-unknown",
		AgentType: "unknown",
	})
	if !errors.Is(err, apperrors.ErrRuntimeAgentNotFound) {
		t.Fatalf("CreateSession() error = %v, want agent not found", err)
	}
}

// TestStartTurnRejectsSessionWithoutAgent 验证缺失 Agent 绑定的历史会话不会
// 退回调用方传入的 Agent。
func TestStartTurnRejectsSessionWithoutAgent(t *testing.T) {
	repository := &fakeSessionRepository{
		sessions: map[string]domain.Session{
			"session-without-agent": {ID: "session-without-agent"},
		},
	}
	manager := NewManagerWithRepositories(repository, nil, nil, nil, nil, nil)
	testAgent := newSessionTestAgent(
		t,
		newSessionHistoryLLM(),
		newSessionTestRegistry(t, "read"),
	)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}

	_, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-without-agent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("resume")},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "has no agent type binding") {
		t.Fatalf("StartTurn() error = %v, want missing agent type binding error", err)
	}
}
