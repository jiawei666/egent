package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/glebarez/go-sqlite"
	"github.com/pressly/goose/v3"
)

// TestAddSessionAgentToolsBackfillsLegacySessions 验证旧主会话、带父关系的
// 子会话以及早期只有 sub_ 标题的子会话都得到正确的 Agent 类型绑定。
func TestAddSessionAgentToolsBackfillsLegacySessions(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "migration.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatalf("open migrations: %v", err)
	}
	goose.SetBaseFS(migrations)
	defer goose.SetBaseFS(nil)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set dialect: %v", err)
	}
	if err := goose.UpToContext(ctx, db, ".", 6); err != nil {
		t.Fatalf("migrate to version 6: %v", err)
	}

	now := time.Now().UTC()
	for _, session := range []struct {
		id       string
		title    string
		parentID string
	}{
		{id: "session-main", title: "main"},
		{id: "session-child", title: "child", parentID: "session-main"},
		{id: "session-legacy-child", title: "sub_legacy task"},
	} {
		if _, err := db.ExecContext(
			ctx,
			`INSERT INTO sessions (
				id, title, initial_instruction, turn_count,
				created_at, updated_at, parent_session_id
			) VALUES (?, ?, '', 0, ?, ?, ?)`,
			session.id,
			session.title,
			now,
			now,
			session.parentID,
		); err != nil {
			t.Fatalf("insert %s: %v", session.id, err)
		}
	}

	if err := goose.UpContext(ctx, db, "."); err != nil {
		t.Fatalf("run version 7: %v", err)
	}

	for _, test := range []struct {
		id        string
		agentType string
	}{
		{id: "session-main", agentType: "main"},
		{id: "session-child", agentType: "sub"},
		{id: "session-legacy-child", agentType: "sub"},
	} {
		var agentType, toolRefs string
		if err := db.QueryRowContext(
			ctx,
			`SELECT agent_type, tool_refs
			 FROM sessions WHERE id = ?`,
			test.id,
		).Scan(&agentType, &toolRefs); err != nil {
			t.Fatalf("read %s: %v", test.id, err)
		}
		if agentType != test.agentType {
			t.Fatalf("%s agent = %q, want %q", test.id, agentType, test.agentType)
		}
		var refs []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal([]byte(toolRefs), &refs); err != nil {
			t.Fatalf("%s tool refs JSON: %v", test.id, err)
		}
		wantTools := 7
		if test.agentType == "main" {
			wantTools = 8
		}
		if len(refs) != wantTools {
			t.Fatalf("%s tools = %d, want %d", test.id, len(refs), wantTools)
		}
		if refs[0].Name != "read" || refs[0].Kind != "function" {
			t.Fatalf("%s first tool = %#v, want read/function", test.id, refs[0])
		}
		if test.agentType == "main" && refs[len(refs)-1].Name != "subagent" {
			t.Fatalf("%s last tool = %q, want subagent", test.id, refs[len(refs)-1].Name)
		}
	}

	if err := goose.DownToContext(ctx, db, ".", 6); err != nil {
		t.Fatalf("rollback version 7: %v", err)
	}
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(sessions)`)
	if err != nil {
		t.Fatalf("read table info: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			columnID    int
			name        string
			columnType  string
			notNull     int
			defaultText sql.NullString
			primaryKey  int
		)
		if err := rows.Scan(
			&columnID,
			&name,
			&columnType,
			&notNull,
			&defaultText,
			&primaryKey,
		); err != nil {
			t.Fatalf("scan table info: %v", err)
		}
		if name == "agent_type" || name == "tool_refs" {
			t.Fatalf("column %s still exists after rollback", name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read table info: %v", err)
	}
}
