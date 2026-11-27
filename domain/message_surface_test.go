package domain

import (
	"testing"
	"time"
)

// TestBuildVisibleMessagesUsesOnlyLatestCompactionSummary 验证只投影最新压缩摘要。
func TestBuildVisibleMessagesUsesOnlyLatestCompactionSummary(t *testing.T) {
	t.Parallel()

	createdAt := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	messages := []Message{
		textMessage("raw-1", 1, "old one"),
		textMessage("raw-2", 2, "old two"),
		textMessage("raw-3", 3, "compacted later"),
		textMessage("raw-4", 4, "latest question"),
	}
	compactions := []ContextCompaction{
		{
			ID:                 "compaction-new",
			SummaryMessage:     textMessage("summary-new", 1, "latest summary"),
			ShadowedMessageIDs: []string{"summary-old", "raw-3"},
			StartSequence:      1,
			EndSequence:        3,
			CreatedAt:          createdAt.Add(time.Minute),
		},
		{
			ID:                 "compaction-old",
			SummaryMessage:     textMessage("summary-old", 1, "old summary"),
			ShadowedMessageIDs: []string{"raw-1", "raw-2"},
			StartSequence:      1,
			EndSequence:        2,
			CreatedAt:          createdAt,
		},
	}

	surface := BuildVisibleMessages(messages, compactions)
	if len(surface) != 2 {
		t.Fatalf("surface length = %d, want 2", len(surface))
	}
	if surface[0].ID != "summary-new" {
		t.Fatalf("surface[0] = %q, want latest summary", surface[0].ID)
	}
	if surface[1].ID != "raw-4" {
		t.Fatalf("surface[1] = %q, want latest raw message", surface[1].ID)
	}
	for _, message := range surface {
		if message.ID == "summary-old" {
			t.Fatal("old compaction summary remained visible")
		}
	}
}

// textMessage 构造一条用于投影测试的文本消息。
func textMessage(id string, sequence int64, text string) Message {
	return Message{
		ID:       id,
		Sequence: sequence,
		Role:     RoleUser,
		Parts: []ContentPart{
			TextPart{Text: text},
		},
	}
}
