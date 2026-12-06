package contextmgr

import (
	"context"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestPrepareRequestUsesContextAnchor 验证真实用量锚覆盖的历史不再估算，
// 只估算锚之后新增的消息。
func TestPrepareRequestUsesContextAnchor(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})
	first := domain.Message{
		ID:       "first",
		Sequence: 1,
		Role:     domain.RoleUser,
		Parts:    []domain.ContentPart{domain.TextPart{Text: "hello"}},
	}
	second := domain.Message{
		ID:       "second",
		Sequence: 2,
		Role:     domain.RoleAssistant,
		Parts:    []domain.ContentPart{domain.TextPart{Text: "world"}},
	}

	prepared, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: []domain.Message{first}},
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if prepared.Anchor == nil {
		t.Fatal("Anchor = nil, want a candidate anchor")
	}
	anchor := *prepared.Anchor
	anchor.Tokens = 500_000

	anchored, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{
			Messages:      []domain.Message{first, second},
			ContextAnchor: anchor,
		},
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	want := anchor.Tokens + newTokenEstimator().estimateMessages([]domain.Message{second})
	if anchored.EstimatedInputTokens != want {
		t.Fatalf(
			"EstimatedInputTokens = %d, want %d (anchor plus delta)",
			anchored.EstimatedInputTokens,
			want,
		)
	}
	if anchored.Anchor == nil || anchored.Anchor.Sequence != 2 {
		t.Fatalf("Anchor = %+v, want sequence 2", anchored.Anchor)
	}
}

// TestPrepareRequestIgnoresStaleAnchor 验证信封变化后不再使用旧锚。
func TestPrepareRequestIgnoresStaleAnchor(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})
	message := domain.Message{
		ID:       "first",
		Sequence: 1,
		Role:     domain.RoleUser,
		Parts:    []domain.ContentPart{domain.TextPart{Text: "hello"}},
	}
	request := domain.LLMRequest{Messages: []domain.Message{message}}
	prepared, err := manager.PrepareRequestWithCompaction(
		context.Background(), request, domain.ModelLimits{}, nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if prepared.Anchor == nil {
		t.Fatal("Anchor = nil, want a candidate anchor")
	}

	request.ContextAnchor = domain.ContextAnchor{
		Tokens:   500_000,
		Sequence: 1,
		Envelope: prepared.Anchor.Envelope + "-stale",
	}
	stale, err := manager.PrepareRequestWithCompaction(
		context.Background(), request, domain.ModelLimits{}, nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if stale.EstimatedInputTokens == 500_000 {
		t.Fatal("stale anchor was used, want a full estimate")
	}
	if stale.EstimatedInputTokens != prepared.EstimatedInputTokens {
		t.Fatalf(
			"EstimatedInputTokens = %d, want the unanchored %d",
			stale.EstimatedInputTokens,
			prepared.EstimatedInputTokens,
		)
	}
}
