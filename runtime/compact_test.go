package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"github.com/jiawei666/egent/storage/sqlite/repository"
)

// newCompactTestManager 创建一个带小窗口上下文的持久化 Runtime。
func newCompactTestManager(
	t *testing.T,
) (*Manager, domain.MessageRepository, domain.CompactionRepository) {
	t.Helper()
	db := openRuntimePersistenceDB(t)
	sessions := repository.NewSessionStore(db, time.UTC)
	messages := repository.NewMessageStore(db, time.UTC)
	compactions := repository.NewCompactionStore(db, time.UTC)

	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   2_000,
			MaxOutputTokens: 500,
		},
		TriggerRatio:  0.5,
		HeadroomRatio: 0.1,
		RetainRatio:   0.1,
	})
	if err != nil {
		t.Fatalf("contextmgr.NewManager() error = %v", err)
	}
	worker, err := agent.NewReActAgent(agent.ReActConfig{
		Model:                fakeLLM{},
		ContextManager:       contextManager,
		MessageRepository:    messages,
		CompactionRepository: compactions,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	manager := NewManagerWithRepositories(sessions, messages, compactions, nil, nil, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: worker,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	return manager, messages, compactions
}

// TestCompactSessionWritesCheckpoint 验证主动压缩会生成检查点并刷新缓存。
func TestCompactSessionWritesCheckpoint(t *testing.T) {
	t.Parallel()

	manager, messages, compactions := newCompactTestManager(t)
	createRuntimeTestSession(t, manager, "compact-session", domain.AgentTypeMain)

	if _, err := messages.Append(context.Background(), []domain.Message{
		{
			ID:           "old",
			SessionID:    "compact-session",
			Sequence:     1,
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{
				// 约 10k token：主动压缩只留最近两成，其余要够得上一份摘要的长度。
				domain.TextPart{Text: strings.Repeat("a", 40_000)},
			},
		},
		{
			ID:           "older",
			SessionID:    "compact-session",
			Sequence:     2,
			TurnSequence: 2,
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: strings.Repeat("b", 800)},
			},
		},
		{
			ID:           "latest",
			SessionID:    "compact-session",
			Sequence:     3,
			TurnSequence: 3,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "latest question"}},
		},
	}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}
	if _, err := manager.reloadSession(context.Background(), "compact-session"); err != nil {
		t.Fatalf("reloadSession() error = %v", err)
	}

	compaction, err := manager.CompactSession(
		context.Background(),
		"compact-session",
	)
	if err != nil {
		t.Fatalf("CompactSession() error = %v", err)
	}
	if compaction == nil {
		t.Fatal("CompactSession() = nil, want a checkpoint")
	}
	if compaction.SessionID != "compact-session" {
		t.Fatalf("compaction session = %q, want the compacted session", compaction.SessionID)
	}
	if compaction.AfterTokens >= compaction.BeforeTokens {
		t.Fatalf(
			"Before/After tokens = %d/%d, want after < before",
			compaction.BeforeTokens,
			compaction.AfterTokens,
		)
	}

	stored, err := compactions.List(context.Background(), "compact-session")
	if err != nil {
		t.Fatalf("List(compactions) error = %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("stored compactions = %d, want 1", len(stored))
	}

	// 缓存已经刷新：模型可见历史只剩摘要和最新消息。
	visible, err := manager.sessionMessages(context.Background(), "compact-session")
	if err != nil {
		t.Fatalf("sessionMessages() error = %v", err)
	}
	if len(visible) != 3 {
		t.Fatalf("visible messages = %d, want 3", len(visible))
	}
	if got := visible[len(visible)-1]; messageText(got) != "latest question" {
		t.Fatalf("retained message = %q, want latest question", messageText(got))
	}
	if visible[0].Source.Kind != domain.MessageSourceCompaction {
		t.Fatalf(
			"leading source = %q, want %q",
			visible[0].Source.Kind,
			domain.MessageSourceCompaction,
		)
	}
}

// TestCompactSessionKeepsShortHistory 验证历史未超出目标时不写检查点。
func TestCompactSessionKeepsShortHistory(t *testing.T) {
	t.Parallel()

	manager, messages, compactions := newCompactTestManager(t)
	createRuntimeTestSession(t, manager, "short-session", domain.AgentTypeMain)
	if _, err := messages.Append(context.Background(), []domain.Message{{
		ID:           "latest",
		SessionID:    "short-session",
		Sequence:     1,
		TurnSequence: 1,
		Role:         domain.RoleUser,
		Parts:        []domain.ContentPart{domain.TextPart{Text: "hi"}},
	}}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}

	compaction, err := manager.CompactSession(context.Background(), "short-session")
	if err != nil {
		t.Fatalf("CompactSession() error = %v", err)
	}
	if compaction != nil {
		t.Fatal("CompactSession() = checkpoint, want nil for a short history")
	}
	stored, err := compactions.List(context.Background(), "short-session")
	if err != nil {
		t.Fatalf("List(compactions) error = %v", err)
	}
	if len(stored) != 0 {
		t.Fatalf("stored compactions = %d, want 0", len(stored))
	}
}

// TestCompactSessionRejectsRunningTurn 验证会话有运行中轮次时不执行压缩。
func TestCompactSessionRejectsRunningTurn(t *testing.T) {
	t.Parallel()

	manager := NewManager()
	model := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "done",
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, model),
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "busy-session", domain.AgentTypeMain)

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "busy-session",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("running task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	select {
	case <-model.started:
	case <-time.After(2 * time.Second):
		t.Fatal("model did not start")
	}

	if _, err := manager.CompactSession(
		context.Background(),
		"busy-session",
	); !errors.Is(err, apperrors.ErrRuntimeSessionBusy) {
		t.Fatalf(
			"CompactSession() error = %v, want ErrRuntimeSessionBusy",
			err,
		)
	}

	close(model.release)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
}

// TestCompactSessionReusesRegisteredAgent 验证主动压缩不按会话工具快照重建 Agent。
//
// 压缩只读取上下文配置并调用摘要模型，重建工具注册表和 Agent 是纯开销。
func TestCompactSessionReusesRegisteredAgent(t *testing.T) {
	t.Parallel()

	db := openRuntimePersistenceDB(t)
	sessions := repository.NewSessionStore(db, time.UTC)
	messages := repository.NewMessageStore(db, time.UTC)
	compactions := repository.NewCompactionStore(db, time.UTC)

	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   2_000,
			MaxOutputTokens: 500,
		},
		TriggerRatio:  0.5,
		HeadroomRatio: 0.1,
		RetainRatio:   0.1,
	})
	if err != nil {
		t.Fatalf("contextmgr.NewManager() error = %v", err)
	}
	worker, err := agent.NewReActAgent(agent.ReActConfig{
		Model:                fakeLLM{},
		ContextManager:       contextManager,
		MessageRepository:    messages,
		CompactionRepository: compactions,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	tools, err := domain.NewToolRegistry(&compactTestTool{})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}

	created := 0
	manager := NewManagerWithRepositories(sessions, messages, compactions, nil, nil, nil)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: worker,
		Tools: tools,
		NewAgent: func(*domain.ToolRegistry) (agent.Agent, error) {
			created++
			return worker, nil
		},
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	createRuntimeTestSession(t, manager, "reuse-session", domain.AgentTypeMain)
	if _, err := messages.Append(context.Background(), []domain.Message{
		{
			ID:           "old",
			SessionID:    "reuse-session",
			Sequence:     1,
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{
				// 约 10k token：主动压缩只留最近两成，其余要够得上一份摘要的长度。
				domain.TextPart{Text: strings.Repeat("a", 40_000)},
			},
		},
		{
			ID:           "older",
			SessionID:    "reuse-session",
			Sequence:     2,
			TurnSequence: 2,
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: strings.Repeat("b", 800)},
			},
		},
		{
			ID:           "latest",
			SessionID:    "reuse-session",
			Sequence:     3,
			TurnSequence: 3,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "latest question"}},
		},
	}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}

	if _, err := manager.CompactSession(
		context.Background(),
		"reuse-session",
	); err != nil {
		t.Fatalf("CompactSession() error = %v", err)
	}
	if created != 0 {
		t.Fatalf("session agents created = %d, want 0", created)
	}
}

// compactTestTool 是满足工具接口的占位实现，只为让会话带上工具快照。
type compactTestTool struct{}

// Definition 返回占位工具定义。
func (t *compactTestTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{Name: "compact-test-tool"}
}

// Execute 返回空结果。
func (t *compactTestTool) Execute(
	context.Context,
	domain.ToolExecutionContext,
	json.RawMessage,
) domain.ToolResult {
	return domain.ToolResult{}
}

// IsConcurrencySafe 声明占位工具可以并发执行。
func (t *compactTestTool) IsConcurrencySafe(json.RawMessage) bool {
	return true
}
