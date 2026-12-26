package history

import (
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	modelcontext "github.com/jiawei666/egent/domain/conversation/modelcontext"
)

import "testing"

func Test多次压缩仅保留最新摘要且不修改原始历史(t *testing.T) {
	original := []convmessage.Message{{ID: "a", Sequence: 1}, {ID: "b", Sequence: 2}, {ID: "c", Sequence: 3}}
	view := VisibleMessages(original, []modelcontext.ContextCompaction{
		{StartSequence: 1, EndSequence: 1, ShadowedMessageIDs: []string{"a"}, SummaryMessage: convmessage.Message{ID: "old"}},
		{StartSequence: 2, EndSequence: 2, ShadowedMessageIDs: []string{"b"}, SummaryMessage: convmessage.Message{ID: "new"}},
	})
	if len(view) != 2 || view[0].ID != "new" || view[1].ID != "c" {
		t.Fatal(view)
	}
	if original[0].ID != "a" || original[1].ID != "b" || original[2].ID != "c" {
		t.Fatal(original)
	}
}
