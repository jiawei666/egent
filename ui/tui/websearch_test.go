package tui

import (
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestMessageTextIgnoresWebSearchSources 验证联网搜索来源不写进助手正文。
//
// 来源只在观测层展示。TUI 若把它拼成 Markdown 链接列表，Glamour 会在链接
// 文字后再补一遍 URL，而 OpenAI 侧来源不带标题、链接文字本身就是 URL，
// 于是同一段 URL 会在终端里打印两遍并挤占宽度。
func TestMessageTextIgnoresWebSearchSources(t *testing.T) {
	message := domain.Message{
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "answer"},
			domain.WebSearchPart{
				Query: "egent",
				Results: []domain.WebSearchResult{
					{URL: "https://example.com/a", Title: "Example"},
				},
			},
			&domain.WebSearchPart{
				Query:   "egent",
				Results: []domain.WebSearchResult{{URL: "https://example.com/b"}},
			},
		},
	}
	text := messageText(message)
	if text != "answer" {
		t.Fatalf("messageText() = %q, 期望只保留正文", text)
	}
	for _, unwanted := range []string{"Sources", "example.com", "Example"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("messageText() = %q, 不应包含 %q", text, unwanted)
		}
	}
}

// TestMessageTextSkipsSearchOnlyMessage 验证只有搜索来源的消息不产生正文。
func TestMessageTextSkipsSearchOnlyMessage(t *testing.T) {
	message := domain.Message{
		Parts: []domain.ContentPart{
			domain.WebSearchPart{
				Query:   "egent",
				Results: []domain.WebSearchResult{{URL: "https://example.com/a"}},
			},
		},
	}
	if text := messageText(message); text != "" {
		t.Fatalf("messageText() = %q, 期望空正文", text)
	}
}
