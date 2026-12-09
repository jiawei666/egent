package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/storage/sqlite/migration"
	"gorm.io/gorm"
)

// TestRepositoriesPreserveRawAndDeriveCompactedSurface 验证仓储保留原始消息并能派生压缩视图。
func TestRepositoriesPreserveRawAndDeriveCompactedSurface(t *testing.T) {
	db := openPersistenceTestDB(t)
	location := time.UTC
	sessions := NewSessionStore(db, location)
	messages := NewMessageStore(db, location)
	compactions := NewCompactionStore(db, location)
	ctx := context.Background()

	if err := sessions.Create(ctx, &domain.Session{
		ID:        "session-1",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	appended, err := messages.Append(ctx, []domain.Message{
		{
			SessionID:    "session-1",
			TurnID:       "turn-1",
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "old one"}},
			CreatedAt:    time.Now(),
		},
		{
			SessionID:    "session-1",
			TurnID:       "turn-1",
			TurnSequence: 1,
			Role:         domain.RoleAssistant,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "old two"}},
			CreatedAt:    time.Now(),
		},
		{
			SessionID:    "session-1",
			TurnID:       "turn-2",
			TurnSequence: 2,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "latest"}},
			CreatedAt:    time.Now(),
		},
	})
	if err != nil {
		t.Fatalf("Append() error = %v", err)
	}
	if appended[0].Sequence != 1 || appended[1].Sequence != 2 || appended[2].Sequence != 3 {
		t.Fatalf("sequences = %d,%d,%d, want 1,2,3",
			appended[0].Sequence,
			appended[1].Sequence,
			appended[2].Sequence,
		)
	}

	summaryMessage := domain.Message{
		ID:           "summary-1",
		Role:         domain.RoleUser,
		TurnID:       "turn-2",
		TurnSequence: 2,
		Source:       domain.MessageSource{Kind: domain.MessageSourceCompaction},
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "<compacted-summary>old facts</compacted-summary>"},
		},
		CreatedAt: time.Now(),
	}
	if err := compactions.Append(ctx, domain.ContextCompaction{
		ID:                 "compaction-1",
		SessionID:          "session-1",
		TurnID:             "turn-2",
		TurnSequence:       2,
		Summary:            "old facts",
		SummaryMessage:     summaryMessage,
		ShadowedMessageIDs: []string{appended[0].ID, appended[1].ID},
		StartSequence:      1,
		EndSequence:        2,
		BeforeTokens:       100,
		AfterTokens:        20,
		CreatedAt:          time.Now(),
	}); err != nil {
		t.Fatalf("AppendCompaction() error = %v", err)
	}

	raw, err := messages.List(ctx, "session-1")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	storedCompactions, err := compactions.List(ctx, "session-1")
	if err != nil {
		t.Fatalf("compactions.List() error = %v", err)
	}
	surface := domain.BuildVisibleMessages(raw, storedCompactions)
	if len(surface) != 2 {
		t.Fatalf("surface length = %d, want 2", len(surface))
	}
	if !strings.Contains(messageText(surface[0]), "compacted-summary") {
		t.Fatalf("surface[0] = %q, want summary", messageText(surface[0]))
	}
	if got := messageText(surface[1]); got != "latest" {
		t.Fatalf("surface[1] = %q, want latest", got)
	}
	if surface[0].TurnSequence != 2 {
		t.Fatalf("summary turn sequence = %d, want 2", surface[0].TurnSequence)
	}

	if len(raw) != 3 {
		t.Fatalf("raw messages = %d, want 3", len(raw))
	}
	if messageText(raw[0]) != "old one" {
		t.Fatal("raw messages were rewritten")
	}
}

// TestMessageStoreRoundTripsMultimodalParts 验证图片和文档分段可以无损持久化。
func TestMessageStoreRoundTripsMultimodalParts(t *testing.T) {
	db := openPersistenceTestDB(t)
	location := time.UTC
	sessions := NewSessionStore(db, location)
	messages := NewMessageStore(db, location)
	ctx := context.Background()

	if err := sessions.Create(ctx, &domain.Session{
		ID:        "session-files",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	_, err := messages.Append(ctx, []domain.Message{
		{
			SessionID:    "session-files",
			TurnID:       "turn-1",
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: "inspect"},
				domain.ImagePart{
					URL:     "data:image/png;base64,image",
					AltText: "screenshot",
				},
				domain.DocumentPart{
					Base64Data: "cGRm",
					FileName:   "report.pdf",
					MediaType:  "application/pdf",
				},
			},
			CreatedAt: time.Now(),
		},
		{
			SessionID:    "session-files",
			TurnID:       "turn-1",
			TurnSequence: 1,
			Role:         domain.RoleTool,
			Parts: []domain.ContentPart{
				domain.ToolResultPart{
					CallID:  "call_1",
					Content: "attached",
					ContentParts: []domain.ContentPart{
						domain.ImagePart{
							URL: "https://example.com/tool-image.png",
						},
						domain.DocumentPart{
							URL:       "https://example.com/tool-report.pdf",
							FileName:  "tool-report.pdf",
							MediaType: "application/pdf",
						},
					},
				},
			},
			CreatedAt: time.Now(),
		},
	})
	if err != nil {
		t.Fatalf("Append() error = %v", err)
	}

	stored, err := messages.List(ctx, "session-files")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("stored messages = %d, want 2", len(stored))
	}
	userParts := stored[0].Parts
	if len(userParts) != 3 {
		t.Fatalf("user parts = %d, want 3", len(userParts))
	}
	image, ok := userParts[1].(domain.ImagePart)
	if !ok ||
		image.URL != "data:image/png;base64,image" ||
		image.AltText != "screenshot" {
		t.Fatalf("stored image = %#v", userParts[1])
	}
	document, ok := userParts[2].(domain.DocumentPart)
	if !ok ||
		document.Base64Data != "cGRm" ||
		document.FileName != "report.pdf" ||
		document.MediaType != "application/pdf" {
		t.Fatalf("stored document = %#v", userParts[2])
	}
	toolResult, ok := stored[1].Parts[0].(domain.ToolResultPart)
	if !ok || len(toolResult.ContentParts) != 2 {
		t.Fatalf("stored tool result = %#v", stored[1].Parts[0])
	}
	toolImage, ok := toolResult.ContentParts[0].(domain.ImagePart)
	if !ok || toolImage.URL != "https://example.com/tool-image.png" {
		t.Fatalf("stored tool image = %#v", toolResult.ContentParts[0])
	}
	toolDocument, ok := toolResult.ContentParts[1].(domain.DocumentPart)
	if !ok ||
		toolDocument.URL != "https://example.com/tool-report.pdf" ||
		toolDocument.FileName != "tool-report.pdf" {
		t.Fatalf("stored tool document = %#v", toolResult.ContentParts[1])
	}
}

// TestSchemaHasNoForeignKeys 验证所有业务表都没有外键约束。
func TestSchemaHasNoForeignKeys(t *testing.T) {
	db := openPersistenceTestDB(t)

	var tables []string
	if err := db.Raw(`
		SELECT name
		FROM sqlite_schema
		WHERE type = 'table'
		  AND name NOT LIKE 'sqlite_%'
		  AND name NOT LIKE 'goose_%'
	`).Scan(&tables).Error; err != nil {
		t.Fatalf("list tables: %v", err)
	}
	for _, table := range tables {
		var count int
		if err := db.Raw(
			"SELECT COUNT(*) FROM pragma_foreign_key_list(?)",
			table,
		).Scan(&count).Error; err != nil {
			t.Fatalf("list foreign keys for %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("table %s declares %d foreign keys, want 0", table, count)
		}
	}
}

// TestSessionStoreListsMostRecentSessions 验证会话列表按更新时间倒序并应用上限。
func TestSessionStoreListsMostRecentSessions(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewSessionStore(db, time.UTC)
	ctx := context.Background()
	now := time.Now().UTC()

	for _, session := range []domain.Session{
		{
			ID:        "session-old",
			Title:     "old",
			CreatedAt: now.Add(-3 * time.Hour),
			UpdatedAt: now.Add(-2 * time.Hour),
		},
		{
			ID:        "session-new",
			Title:     "new",
			CreatedAt: now.Add(-2 * time.Hour),
			UpdatedAt: now,
		},
		{
			ID:        "session-middle",
			Title:     "middle",
			CreatedAt: now.Add(-time.Hour),
			UpdatedAt: now.Add(-time.Hour),
		},
	} {
		session := session
		if err := store.Create(ctx, &session); err != nil {
			t.Fatalf("Create(%q) error = %v", session.ID, err)
		}
	}

	sessions, err := store.List(ctx, 2)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("List() length = %d, want 2", len(sessions))
	}
	if sessions[0].ID != "session-new" || sessions[1].ID != "session-middle" {
		t.Fatalf("List() = %#v, want newest sessions first", sessions)
	}
}

// openPersistenceTestDB 创建并迁移仓储测试数据库。
func openPersistenceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlitegorm.Open(":memory:"), &gorm.Config{
		TranslateError: true,
	})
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

// messageText 拼接消息中的文本分段。
func messageText(message domain.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		if value, ok := part.(domain.TextPart); ok {
			text.WriteString(value.Text)
		}
	}
	return text.String()
}

// TestSessionStorePersistsParentSessionID 验证子代理会话的父会话标识可以
// 写入并在读取和列表里保留。
func TestSessionStorePersistsParentSessionID(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewSessionStore(db, time.UTC)
	ctx := context.Background()
	now := time.Now().UTC()

	parent := domain.Session{
		ID:        "session-parent",
		Title:     "main",
		CreatedAt: now,
		UpdatedAt: now,
	}
	child := domain.Session{
		ID:              "session-child",
		Title:           "sub_read login",
		ParentSessionID: "session-parent",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := store.Create(ctx, &parent); err != nil {
		t.Fatalf("Create(parent) error = %v", err)
	}
	if err := store.Create(ctx, &child); err != nil {
		t.Fatalf("Create(child) error = %v", err)
	}

	got, err := store.Get(ctx, child.ID)
	if err != nil {
		t.Fatalf("Get(child) error = %v", err)
	}
	if got.ParentSessionID != parent.ID {
		t.Fatalf("child parent session = %q, want %q", got.ParentSessionID, parent.ID)
	}

	sessions, err := store.List(ctx, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, session := range sessions {
		if session.ID == child.ID && session.ParentSessionID != parent.ID {
			t.Fatalf("listed child parent = %q, want %q", session.ParentSessionID, parent.ID)
		}
	}
}

// TestSessionStorePersistsAgentAndToolRefs 验证会话绑定的 Agent 类型和有序工具引用
// 可以创建、读取和列表。
func TestSessionStorePersistsAgentAndToolRefs(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewSessionStore(db, time.UTC)
	ctx := context.Background()
	now := time.Now().UTC()

	session := domain.Session{
		ID:        "session-agent",
		Title:     "sub task",
		AgentType: domain.AgentTypeSub,
		ToolRefs: []domain.ToolRef{
			{Name: "read", Kind: domain.ToolKindFunction},
			{Name: "grep", Kind: domain.ToolKindFunction},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.Create(ctx, &session); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	got, err := store.Get(ctx, session.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.AgentType != domain.AgentTypeSub {
		t.Fatalf("agent type = %q, want sub", got.AgentType)
	}
	if len(got.ToolRefs) != 2 ||
		got.ToolRefs[0].Name != "read" ||
		got.ToolRefs[1].Name != "grep" {
		t.Fatalf("tool refs = %#v, want ordered read,grep", got.ToolRefs)
	}

	sessions, err := store.List(ctx, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, listed := range sessions {
		if listed.ID != session.ID {
			continue
		}
		if listed.AgentType != domain.AgentTypeSub ||
			len(listed.ToolRefs) != 2 ||
			listed.ToolRefs[0].Name != "read" {
			t.Fatalf("listed session = %#v, want original agent config", listed)
		}
	}

	empty := domain.Session{
		ID:        "session-empty-tools",
		AgentType: domain.AgentTypeSub,
		ToolRefs:  []domain.ToolRef{},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.Create(ctx, &empty); err != nil {
		t.Fatalf("Create(empty) error = %v", err)
	}
	storedEmpty, err := store.Get(ctx, empty.ID)
	if err != nil {
		t.Fatalf("Get(empty) error = %v", err)
	}
	if len(storedEmpty.ToolRefs) != 0 {
		t.Fatalf("empty tool refs = %#v, want none", storedEmpty.ToolRefs)
	}
}

// TestSessionStorePersistsClosedAt 验证子代理关闭时间可以写入、读取并保留
// 第一次关闭结果。
func TestSessionStorePersistsClosedAt(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewSessionStore(db, time.UTC)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	session := domain.Session{
		ID:        "session-close",
		Title:     "sub_task",
		AgentType: domain.AgentTypeSub,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.Create(ctx, &session); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.Close(ctx, session.ID, now); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	// 重复关闭保持第一次时间。
	if err := store.Close(ctx, session.ID, now.Add(time.Hour)); err != nil {
		t.Fatalf("Close(second) error = %v", err)
	}

	got, err := store.Get(ctx, session.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !got.ClosedAt.Equal(now) {
		t.Fatalf("closed at = %s, want %s", got.ClosedAt, now)
	}

	sessions, err := store.List(ctx, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, listed := range sessions {
		if listed.ID == session.ID && !listed.ClosedAt.Equal(now) {
			t.Fatalf("listed closed at = %s, want %s", listed.ClosedAt, now)
		}
	}
}

// TestSessionStoreCloseMissingSession 验证关闭不存在的会话返回未找到错误。
func TestSessionStoreCloseMissingSession(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewSessionStore(db, time.UTC)

	err := store.Close(context.Background(), "missing", time.Now())
	if err == nil {
		t.Fatal("Close(missing) error = nil, want not found")
	}
}

// TestSessionStoreListChildren 验证按父会话直接读取未关闭子会话。
func TestSessionStoreListChildren(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewSessionStore(db, time.UTC)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	sessions := []domain.Session{
		{ID: "main", Title: "main", AgentType: domain.AgentTypeMain, CreatedAt: now, UpdatedAt: now},
		{
			ID:              "child-b",
			Title:           "sub_b",
			ParentSessionID: "main",
			AgentType:       domain.AgentTypeSub,
			CreatedAt:       now.Add(2 * time.Second),
			UpdatedAt:       now.Add(2 * time.Second),
		},
		{
			ID:              "child-a",
			Title:           "sub_a",
			ParentSessionID: "main",
			AgentType:       domain.AgentTypeSub,
			CreatedAt:       now.Add(time.Second),
			UpdatedAt:       now.Add(time.Second),
		},
		{
			ID:              "child-closed",
			Title:           "sub_closed",
			ParentSessionID: "main",
			AgentType:       domain.AgentTypeSub,
			ClosedAt:        now,
			CreatedAt:       now.Add(3 * time.Second),
			UpdatedAt:       now.Add(3 * time.Second),
		},
		{
			ID:        "other",
			Title:     "other",
			AgentType: domain.AgentTypeMain,
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
	for index := range sessions {
		if err := store.Create(ctx, &sessions[index]); err != nil {
			t.Fatalf("Create(%s) error = %v", sessions[index].ID, err)
		}
	}

	children, err := store.ListChildren(ctx, "main")
	if err != nil {
		t.Fatalf("ListChildren() error = %v", err)
	}
	if len(children) != 2 ||
		children[0].ID != "child-a" ||
		children[1].ID != "child-b" {
		t.Fatalf("children = %#v, want child-a then child-b", children)
	}
}

// TestSessionStorePersistsWorkingDir 验证工作目录随会话持久化，供侧栏分组使用。
func TestSessionStorePersistsWorkingDir(t *testing.T) {
	db := openPersistenceTestDB(t)
	store := NewSessionStore(db, time.UTC)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	session := domain.Session{
		ID:         "session-dir",
		Title:      "dir",
		WorkingDir: "/Users/example/project",
		AgentType:  domain.AgentTypeMain,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := store.Create(ctx, &session); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	got, err := store.Get(ctx, session.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.WorkingDir != session.WorkingDir {
		t.Fatalf("working dir = %q, want %q", got.WorkingDir, session.WorkingDir)
	}

	sessions, err := store.List(ctx, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(sessions) != 1 || sessions[0].WorkingDir != session.WorkingDir {
		t.Fatalf("listed sessions = %+v, want working dir %q", sessions, session.WorkingDir)
	}
}
