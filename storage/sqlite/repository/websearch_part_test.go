package repository

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
)

// TestWebSearchPartRoundTrip 验证联网搜索分段可以无损持久化和恢复。
func TestWebSearchPartRoundTrip(t *testing.T) {
	original := []domain.ContentPart{
		domain.TextPart{Text: "answer"},
		domain.WebSearchPart{
			CallID:   "ws_1",
			Query:    "egent web search",
			Status:   "completed",
			Provider: "openai",
			Results: []domain.WebSearchResult{
				{
					URL:     "https://example.com/a",
					Title:   "Example",
					Snippet: "snippet",
					PageAge: "2026-01-01",
				},
			},
		},
	}
	encoded, err := marshalParts(original)
	if err != nil {
		t.Fatalf("marshalParts() error = %v", err)
	}
	decoded, err := unmarshalParts(encoded)
	if err != nil {
		t.Fatalf("unmarshalParts() error = %v", err)
	}
	if !reflect.DeepEqual(decoded, original) {
		t.Fatalf("decoded parts = %#v, want %#v", decoded, original)
	}
}

// TestWebSearchPartPersistsThroughSQLite 验证联网搜索分段经仓储读写后仍可恢复。
func TestWebSearchPartPersistsThroughSQLite(t *testing.T) {
	db := openPersistenceTestDB(t)
	location := time.UTC
	sessions := NewSessionStore(db, location)
	messages := NewMessageStore(db, location)
	ctx := context.Background()

	if err := sessions.Create(ctx, &domain.Session{
		ID:        "session-web-search",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	original := domain.Message{
		SessionID:    "session-web-search",
		TurnID:       "turn-1",
		TurnSequence: 1,
		Role:         domain.RoleAssistant,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "answer"},
			domain.WebSearchPart{
				CallID:   "ws_1",
				Query:    "egent web search",
				Status:   "completed",
				Provider: "openai",
				Results: []domain.WebSearchResult{
					{URL: "https://example.com/a", Title: "Example"},
				},
			},
		},
		CreatedAt: time.Now(),
	}
	if _, err := messages.Append(ctx, []domain.Message{original}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}

	loaded, err := messages.List(ctx, "session-web-search")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("message count = %d, want 1", len(loaded))
	}
	if !reflect.DeepEqual(loaded[0].Parts, original.Parts) {
		t.Fatalf("loaded parts = %#v, want %#v", loaded[0].Parts, original.Parts)
	}
}
