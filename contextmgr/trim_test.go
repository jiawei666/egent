package contextmgr

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// longHistory 构造 9 条各约 1000 token 的旧消息和一条最新消息。
//
// 以 10k 窗口、trigger 0.8、headroom 0.05、retain 0.1 配置为例：
// 目标是 7500 token，保留水位是 1000 token，即触发压缩时应丢弃 8 条，
// 只裁到目标预算则只丢 2 条。
func longHistory() []domain.Message {
	messages := make([]domain.Message, 0, 10)
	for index := 0; index < 9; index++ {
		messages = append(messages, domain.Message{
			ID:       fmt.Sprintf("old-%d", index),
			Sequence: int64(index + 1),
			Role:     domain.RoleUser,
			Parts:    []domain.ContentPart{domain.TextPart{Text: strings.Repeat("a", 4_000)}},
		})
	}
	return append(messages, domain.Message{
		ID:       "latest",
		Sequence: 10,
		Role:     domain.RoleUser,
		Parts:    []domain.ContentPart{domain.TextPart{Text: "latest question"}},
	})
}

// TestAutoCompactionTrimsToRetainWatermark 验证自动压缩一次裁到保留水位，
// 而不是只裁到刚好低于目标预算。
func TestAutoCompactionTrimsToRetainWatermark(t *testing.T) {
	t.Parallel()

	summarizer := NewLLMSummarizer(&summaryModel{
		response: domain.LLMResponse{
			Message: domain.Message{
				Role:  domain.RoleAssistant,
				Parts: []domain.ContentPart{domain.TextPart{Text: structuredSummary()}},
			},
			StopReason: domain.LLMStopReasonEndTurn,
		},
	}, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 1_000,
	})
	messages := longHistory()

	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if preparation.CompactionError != nil {
		t.Fatalf("CompactionError = %v", preparation.CompactionError)
	}
	if preparation.Compaction == nil {
		t.Fatal("Compaction = nil, want a checkpoint")
	}
	if got := len(preparation.Compaction.ShadowedMessageIDs); got != 8 {
		t.Fatalf("shadowed messages = %d, want 8 (trim to retain watermark)", got)
	}
	if got := preparation.Compaction.BeforeTokens; got <= preparation.Budget.TargetInputTokens {
		t.Fatalf(
			"BeforeTokens = %d, want more than the target budget %d",
			got,
			preparation.Budget.TargetInputTokens,
		)
	}
	if got := len(preparation.Request.Messages); got != 3 {
		t.Fatalf("request messages = %d, want summary plus 2 retained", got)
	}
	if got, limit := preparation.EstimatedInputTokens, preparation.Budget.RetainTokens+2_000; got > limit {
		t.Fatalf(
			"estimated input = %d, want within retain watermark (%d)",
			got,
			limit,
		)
	}
}

// TestAutoCompactionFallbackKeepsTargetProjection 验证摘要失败时退回只裁到
// 目标预算的确定性投影，不会把准备交给摘要的更深历史一起丢掉。
func TestAutoCompactionFallbackKeepsTargetProjection(t *testing.T) {
	t.Parallel()

	summarizer := NewLLMSummarizer(&summaryModel{err: context.DeadlineExceeded}, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 1_000,
	})

	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: longHistory()},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if preparation.Compaction != nil {
		t.Fatal("Compaction != nil, want deterministic fallback")
	}
	if preparation.CompactionError == nil {
		t.Fatal("CompactionError = nil, want summary failure")
	}
	if got := len(preparation.Request.Messages); got != 8 {
		t.Fatalf("request messages = %d, want the target projection of 8", got)
	}
}
