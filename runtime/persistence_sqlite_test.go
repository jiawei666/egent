package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/storage/sqlite/migration"
	"github.com/jiawei666/egent/storage/sqlite/repository"
	"gorm.io/gorm"
)

// TestRuntimePersistsCompactionAndRawMessages 验证压缩检查点与原始消息均持久化，
// 并在重启后恢复正确的模型可见历史。
func TestRuntimePersistsCompactionAndRawMessages(t *testing.T) {
	db := openRuntimePersistenceDB(t)
	location := time.UTC
	sessions := repository.NewSessionStore(db, location)
	messages := repository.NewMessageStore(db, location)
	compactions := repository.NewCompactionStore(db, location)

	manager := NewManagerWithRepositories(sessions, messages, compactions, nil, nil, nil)
	model := &compactionRuntimeModel{}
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
		Model:                model,
		ContextManager:       contextManager,
		MessageRepository:    messages,
		CompactionRepository: compactions,
	})
	if err != nil {
		t.Fatalf("agent.NewReActAgent() error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: worker,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	if _, err := manager.CreateSession(
		context.Background(),
		CreateSessionRequest{
			ID:        "session-compaction",
			AgentType: domain.AgentTypeMain,
		},
	); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-compaction",
		Input: domain.TurnInput{
			Messages: []domain.Message{
				messageWithText("old", strings.Repeat("old ", 1_200)),
				messageWithText("latest", "latest question"),
			},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if !model.summaryCalled {
		t.Fatal("summary model was not called")
	}
	if !model.mainSawSummary {
		t.Fatal("main model did not receive the compaction checkpoint")
	}

	raw, err := messages.List(context.Background(), "session-compaction")
	if err != nil {
		t.Fatalf("messages.List() error = %v", err)
	}
	storedCompactions, err := compactions.List(
		context.Background(),
		"session-compaction",
	)
	if err != nil {
		t.Fatalf("compactions.List() error = %v", err)
	}
	surface := domain.BuildVisibleMessages(raw, storedCompactions)
	if len(surface) != 3 {
		t.Fatalf("surface messages = %d, want summary, latest, final", len(surface))
	}
	if !strings.Contains(messageText(surface[0]), contextmgr.SummaryOpenTag) {
		t.Fatalf("surface[0] = %q, want compacted checkpoint", messageText(surface[0]))
	}
	if got := messageText(surface[1]); got != "latest question" {
		t.Fatalf("surface[1] = %q, want latest question", got)
	}
	if got := messageText(surface[2]); got != "done" {
		t.Fatalf("surface[2] = %q, want done", got)
	}

	if len(raw) != 3 {
		t.Fatalf("raw messages = %d, want old, latest, final", len(raw))
	}
	if got := messageText(raw[0]); !strings.HasPrefix(got, "old ") {
		t.Fatalf("raw[0] = %q, want original old message", got)
	}

	if len(storedCompactions) != 1 {
		t.Fatalf("compactions = %d, want 1", len(storedCompactions))
	}
	if storedCompactions[0].StartSequence != 1 {
		t.Fatalf(
			"compaction start = %d, want 1",
			storedCompactions[0].StartSequence,
		)
	}

	restarted := NewManagerWithRepositories(sessions, messages, compactions, nil, nil, nil)
	if err := restarted.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: worker,
	}); err != nil {
		t.Fatalf("restarted RegisterAgent() error = %v", err)
	}
	second, err := restarted.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "session-compaction",
		Input: domain.TurnInput{
			Messages: []domain.Message{messageWithText("followup", "follow up")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(second) error = %v", err)
	}
	if second.Info().TurnSequence != 2 {
		t.Fatalf(
			"restarted turn sequence = %d, want 2",
			second.Info().TurnSequence,
		)
	}
	if _, err := second.Wait(context.Background()); err != nil {
		t.Fatalf("Wait(second) error = %v", err)
	}
	if len(model.mainRequests) < 2 {
		t.Fatalf("main requests = %d, want at least 2", len(model.mainRequests))
	}
	secondRequest := model.mainRequests[len(model.mainRequests)-1]
	secondText := requestText(secondRequest)
	if !strings.Contains(secondText, contextmgr.SummaryOpenTag) {
		t.Fatal("second turn did not receive the persisted checkpoint")
	}
	if strings.Contains(secondText, "old old old") {
		t.Fatal("second turn received shadowed old history")
	}
}

// compactionRuntimeModel 是记录压缩与主模型请求的测试模型。
type compactionRuntimeModel struct {
	// summaryCalled 记录是否执行过摘要请求。
	summaryCalled bool
	// mainSawSummary 记录主模型是否看到摘要。
	mainSawSummary bool
	// mainRequests 保存主模型请求。
	mainRequests []domain.LLMRequest
}

// Generate 区分摘要请求和主模型请求并返回对应文本。
func (m *compactionRuntimeModel) Generate(
	_ context.Context,
	request domain.LLMRequest,
) (domain.LLMResponse, error) {
	if runtimeIsCompactionRequest(request) {
		m.summaryCalled = true
		return domain.LLMResponse{
			Message: domain.Message{
				Role: domain.RoleAssistant,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: runtimeStructuredSummary()},
				},
			},
			StopReason: domain.LLMStopReasonEndTurn,
		}, nil
	}
	for _, message := range request.Messages {
		if strings.Contains(messageText(message), contextmgr.SummaryOpenTag) {
			m.mainSawSummary = true
		}
	}
	m.mainRequests = append(m.mainRequests, request)
	return domain.LLMResponse{
		Message: domain.Message{
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: "done"},
			},
		},
		StopReason: domain.LLMStopReasonEndTurn,
	}, nil
}

// Stream 复用 Generate 的测试行为。
func (m *compactionRuntimeModel) Stream(
	ctx context.Context,
	request domain.LLMRequest,
	_ domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return m.Generate(ctx, request)
}

// runtimeIsCompactionRequest 判断请求是否包含压缩指令。
func runtimeIsCompactionRequest(request domain.LLMRequest) bool {
	if len(request.Messages) == 0 {
		return false
	}
	return strings.Contains(
		messageText(request.Messages[len(request.Messages)-1]),
		"compaction engine",
	)
}

// runtimeStructuredSummary 返回满足固定章节格式的测试摘要。
func runtimeStructuredSummary() string {
	return strings.Join([]string{
		"## Primary Request and Intent",
		"- test runtime compaction",
		"## Key Technical Concepts",
		"- ReAct",
		"## Files and Code",
		"- runtime/persistence_sqlite_test.go",
		"## Errors and Fixes",
		"- none",
		"## Pending Jobs",
		"- none",
		"## Current Work",
		"- verifying persistence",
		"## Next Step",
		"- none",
		"## Critical Context",
		"- preserve raw history",
	}, "\n")
}

// requestText 拼接请求中全部消息文本。
func requestText(request domain.LLMRequest) string {
	var text strings.Builder
	for _, message := range request.Messages {
		text.WriteString(messageText(message))
		text.WriteByte('\n')
	}
	return text.String()
}

// openRuntimePersistenceDB 创建并迁移 Runtime 测试数据库。
//
// 每个测试使用独立的具名内存库：并行测试共用匿名 ":memory:" 时会互相看到
// 对方的表和主键，导致迁移和写入偶发失败。
func openRuntimePersistenceDB(t *testing.T) *gorm.DB {
	t.Helper()
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	dsn := "file:runtime_test_" + name + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlitegorm.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := migration.Up(context.Background(), sqlDB); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	return db
}
