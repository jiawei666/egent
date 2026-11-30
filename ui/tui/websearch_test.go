package tui

import (
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestMessageTextAppendsWebSearchSources 验证助手正文附带联网搜索来源。
func TestMessageTextAppendsWebSearchSources(t *testing.T) {
	message := domain.Message{
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "answer"},
			domain.WebSearchPart{
				Query: "egent",
				Results: []domain.WebSearchResult{
					{URL: "https://example.com/a", Title: "Example"},
				},
			},
		},
	}
	text := messageText(message)
	for _, want := range []string{
		"answer",
		"**Sources**",
		"Example",
		"https://example.com/a",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("messageText() = %q, missing %q", text, want)
		}
	}
	if strings.Index(text, "answer") > strings.Index(text, "**Sources**") {
		t.Fatalf("messageText() = %q, sources must follow the answer", text)
	}
}
