package contextmgr

import (
	"context"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// summaryModel 是记录摘要请求并返回预设响应的测试模型。
type summaryModel struct {
	// requests 保存收到的模型请求。
	requests []domain.LLMRequest
	// response 是固定返回的模型响应。
	response domain.LLMResponse
	// err 是固定返回的模型错误。
	err error
}

// Generate 记录请求并返回预设响应或错误。
func (m *summaryModel) Generate(
	_ context.Context,
	request domain.LLMRequest,
) (domain.LLMResponse, error) {
	m.requests = append(m.requests, request)
	return m.response, m.err
}

// Stream 复用 Generate 的测试行为。
func (m *summaryModel) Stream(
	ctx context.Context,
	request domain.LLMRequest,
	_ domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return m.Generate(ctx, request)
}

// TestPrepareRequestWithCompactionReplacesOldMessages 验证旧消息被摘要消息替代。
func TestPrepareRequestWithCompactionReplacesOldMessages(t *testing.T) {
	t.Parallel()

	model := &summaryModel{
		response: domain.LLMResponse{
			Message: domain.Message{
				Role: domain.RoleAssistant,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: structuredSummary()},
				},
			},
			StopReason: domain.LLMStopReasonEndTurn,
			Usage:      domain.LLMUsage{InputTokens: 100, OutputTokens: 50},
		},
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   2_000,
		MaxOutputTokens: 500,
	})
	manager.config.TriggerRatio = 0.5
	manager.config.HeadroomRatio = 0.1
	manager.config.RetainRatio = 0.1

	messages := []domain.Message{
		{
			ID:       "old-1",
			Sequence: 1,
			Role:     domain.RoleUser,
			Parts:    []domain.ContentPart{domain.TextPart{Text: strings.Repeat("a", 3_000)}},
		},
		{
			ID:       "old-2",
			Sequence: 2,
			Role:     domain.RoleUser,
			Parts:    []domain.ContentPart{domain.TextPart{Text: strings.Repeat("b", 1_000)}},
		},
		{
			ID:       "latest",
			Sequence: 3,
			Role:     domain.RoleUser,
			Parts:    []domain.ContentPart{domain.TextPart{Text: "latest question"}},
		},
	}

	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{
			InitialInstruction: "You are a coding assistant.",
			RuntimeContext:     "runtime context",
			Messages:           messages,
		},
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
	if preparation.Compaction.StartSequence != 1 ||
		preparation.Compaction.EndSequence != 1 {
		t.Fatalf(
			"compaction range = %d-%d, want 1-1",
			preparation.Compaction.StartSequence,
			preparation.Compaction.EndSequence,
		)
	}
	if preparation.Compaction.AfterTokens >= preparation.Compaction.BeforeTokens {
		t.Fatalf(
			"Before/After tokens = %d/%d, want after < before",
			preparation.Compaction.BeforeTokens,
			preparation.Compaction.AfterTokens,
		)
	}
	if preparation.Compaction.SummaryMessage.Source.Kind != domain.MessageSourceCompaction {
		t.Fatalf("summary source = %q, want compaction", preparation.Compaction.SummaryMessage.Source.Kind)
	}
	if len(preparation.Request.Messages) != 3 {
		t.Fatalf("request messages = %d, want 3", len(preparation.Request.Messages))
	}
	if got := messageText(preparation.Request.Messages[0]); !strings.Contains(got, SummaryOpenTag) {
		t.Fatalf("first request message = %q, want checkpoint", got)
	}
	if got := messageText(preparation.Request.Messages[2]); got != "latest question" {
		t.Fatalf("retained message = %q, want latest question", got)
	}
	if messageText(messages[0]) == messageText(preparation.Request.Messages[0]) {
		t.Fatal("original history was replaced in place")
	}
	if len(model.requests) != 1 {
		t.Fatalf("summary requests = %d, want 1", len(model.requests))
	}
	if model.requests[0].InitialInstruction != "You are a coding assistant." {
		t.Fatalf("summary initial instruction = %q", model.requests[0].InitialInstruction)
	}
	if model.requests[0].RuntimeContext != "" {
		t.Fatalf(
			"summary runtime context = %q, want empty",
			model.requests[0].RuntimeContext,
		)
	}
	if len(model.requests[0].Tools) != 0 {
		t.Fatalf("summary tools = %d, want none", len(model.requests[0].Tools))
	}
	lastPart := model.requests[0].Messages[len(model.requests[0].Messages)-1].Parts[0]
	if text, ok := lastPart.(domain.TextPart); !ok || text.Text != CompactionInstruction {
		t.Fatalf("last summary message = %#v, want compaction instruction", lastPart)
	}
}

// TestPrepareRequestWithCompactionFallsBackWhenSummaryFails 验证摘要失败时保留确定性投影。
func TestPrepareRequestWithCompactionFallsBackWhenSummaryFails(t *testing.T) {
	t.Parallel()

	model := &summaryModel{
		err: context.DeadlineExceeded,
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   2_000,
		MaxOutputTokens: 500,
	})
	manager.config.TriggerRatio = 0.5
	manager.config.HeadroomRatio = 0.1
	manager.config.RetainRatio = 0.1

	messages := []domain.Message{
		{
			ID:       "old-1",
			Sequence: 1,
			Role:     domain.RoleUser,
			Parts:    []domain.ContentPart{domain.TextPart{Text: strings.Repeat("a", 5_000)}},
		},
		{
			ID:       "latest",
			Sequence: 2,
			Role:     domain.RoleUser,
			Parts:    []domain.ContentPart{domain.TextPart{Text: "latest question"}},
		},
	}

	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: messages},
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
	if len(preparation.Request.Messages) != 1 {
		t.Fatalf("request messages = %d, want deterministic projection", len(preparation.Request.Messages))
	}
}

// structuredSummary 返回满足固定格式的测试摘要文本。
func structuredSummary() string {
	return strings.Join([]string{
		"## Primary Request and Intent",
		"- build egent",
		"## Key Technical Concepts",
		"- ReAct",
		"## Files and Code",
		"- agent/react.go",
		"## Errors and Fixes",
		"- none",
		"## Pending Jobs",
		"- none",
		"## Current Work",
		"- context compaction",
		"## Next Step",
		"- add persistence",
		"## Critical Context",
		"- preserve raw history",
	}, "\n")
}
