package contextmgr

import (
	"context"
	"fmt"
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

// TestCompactRetainsRecentTurns 验证主动压缩按轮次保留最近对话，
// 不受窗口阈值影响。
func TestCompactRetainsRecentTurns(t *testing.T) {
	t.Parallel()

	model := &summaryModel{
		response: domain.LLMResponse{
			Message: domain.Message{
				Role:  domain.RoleAssistant,
				Parts: []domain.ContentPart{domain.TextPart{Text: structuredSummary()}},
			},
			StopReason: domain.LLMStopReasonEndTurn,
		},
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	// 窗口极大：自动压缩永远不会触发，用于证明主动压缩不看阈值。
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})

	messages := []domain.Message{
		{
			ID:           "turn-1",
			Sequence:     1,
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: strings.Repeat("a", 12_000)}},
		},
		{
			ID:           "turn-2",
			Sequence:     2,
			TurnSequence: 2,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: strings.Repeat("b", 12_000)}},
		},
		{
			ID:           "turn-3",
			Sequence:     3,
			TurnSequence: 3,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: strings.Repeat("c", 12_000)}},
		},
		{
			ID:           "turn-4",
			Sequence:     4,
			TurnSequence: 4,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "current question"}},
		},
	}

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if preparation.CompactionError != nil {
		t.Fatalf("CompactionError = %v", preparation.CompactionError)
	}
	if preparation.Compaction == nil {
		t.Fatal("Compaction = nil, want a checkpoint below the window threshold")
	}
	if preparation.Compaction.StartSequence != 1 {
		t.Fatalf(
			"compaction start = %d, want the oldest turn",
			preparation.Compaction.StartSequence,
		)
	}
	if preparation.Compaction.EndSequence >= 4 {
		t.Fatalf(
			"compaction end = %d, want the latest turn kept",
			preparation.Compaction.EndSequence,
		)
	}

	last := preparation.Request.Messages[len(preparation.Request.Messages)-1]
	if got := messageText(last); got != "current question" {
		t.Fatalf("last request message = %q, want the current question", got)
	}
	if got := messageText(preparation.Request.Messages[0]); !strings.Contains(got, SummaryOpenTag) {
		t.Fatalf("first request message = %q, want checkpoint", got)
	}
}

// TestCompactWithoutOlderTurnsKeepsHistory 验证历史不超过保留轮次时不压缩。
func TestCompactWithoutOlderTurnsKeepsHistory(t *testing.T) {
	t.Parallel()

	model := &summaryModel{
		response: domain.LLMResponse{
			StopReason: domain.LLMStopReasonEndTurn,
		},
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: []domain.Message{
			{
				ID:           "turn-1",
				Sequence:     1,
				TurnSequence: 1,
				Role:         domain.RoleUser,
				Parts:        []domain.ContentPart{domain.TextPart{Text: "only turn"}},
			},
		}},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if preparation.Compaction != nil {
		t.Fatal("Compaction = checkpoint, want nil within the retained turns")
	}
	if len(model.requests) != 0 {
		t.Fatalf("summary requests = %d, want 0", len(model.requests))
	}
}

// TestCompactShrinksRetainedTurnsUnderBudget 验证最近几轮本身超预算时
// 只保留最后一轮。
func TestCompactShrinksRetainedTurnsUnderBudget(t *testing.T) {
	t.Parallel()

	model := &summaryModel{
		response: domain.LLMResponse{
			Message: domain.Message{
				Role:  domain.RoleAssistant,
				Parts: []domain.ContentPart{domain.TextPart{Text: structuredSummary()}},
			},
			StopReason: domain.LLMStopReasonEndTurn,
		},
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   8_000,
		MaxOutputTokens: 2_000,
	})
	manager.config.TriggerRatio = 0.5
	manager.config.HeadroomRatio = 0.1
	manager.config.RetainRatio = 0.1

	messages := []domain.Message{
		{
			ID:           "turn-1",
			Sequence:     1,
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: strings.Repeat("a", 20_000)}},
		},
		{
			ID:           "turn-2",
			Sequence:     2,
			TurnSequence: 2,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: strings.Repeat("b", 20_000)}},
		},
		{
			ID:           "turn-3",
			Sequence:     3,
			TurnSequence: 3,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "current question"}},
		},
	}

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if preparation.Compaction == nil {
		t.Fatal("Compaction = nil, want a checkpoint")
	}
	if preparation.Compaction.EndSequence >= 3 {
		t.Fatalf(
			"compaction end sequence = %d, want the latest turn kept",
			preparation.Compaction.EndSequence,
		)
	}
	last := preparation.Request.Messages[len(preparation.Request.Messages)-1]
	if got := messageText(last); got != "current question" {
		t.Fatalf("last request message = %q, want the current question", got)
	}
}

// TestCompactSingleTurnKeepsHistory 验证只有一轮时没有可压缩的历史。
func TestCompactSingleTurnKeepsHistory(t *testing.T) {
	t.Parallel()

	model := &summaryModel{response: domain.LLMResponse{StopReason: domain.LLMStopReasonEndTurn}}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   2_000,
		MaxOutputTokens: 500,
	})

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: []domain.Message{{
			ID:           "turn-1",
			Sequence:     1,
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "only turn"}},
		}}},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if preparation.Compaction != nil {
		t.Fatal("Compaction = checkpoint, want nil for a single turn")
	}
}

// TestCompactRetainBudgetCapsRetainedTurns 验证主动压缩的保留量受自动压缩的
// 保留预算约束，不会因为会话很大就保留过多历史。
func TestCompactKeepsOnlyRecentTurns(t *testing.T) {
	t.Parallel()

	model := &summaryModel{
		response: domain.LLMResponse{
			Message: domain.Message{
				Role:  domain.RoleAssistant,
				Parts: []domain.ContentPart{domain.TextPart{Text: structuredSummary()}},
			},
			StopReason: domain.LLMStopReasonEndTurn,
		},
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   40_000,
		MaxOutputTokens: 5_000,
	})

	// 每轮约 4000 tokens，共六轮：按历史两成保留，只留下最近两轮。
	messages := make([]domain.Message, 0, 6)
	for index := 1; index <= 6; index++ {
		messages = append(messages, domain.Message{
			ID:           "turn",
			Sequence:     int64(index),
			TurnSequence: uint64(index),
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: strings.Repeat("a", 16_000)},
			},
		})
	}

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("CompactSession() error = %v", err)
	}
	if preparation.Compaction == nil {
		t.Fatal("Compaction = nil, want a checkpoint")
	}
	if preparation.Compaction.EndSequence >= 6 {
		t.Fatalf(
			"compaction end = %d, want the latest turns kept",
			preparation.Compaction.EndSequence,
		)
	}
	if preparation.Compaction.StartSequence > 5 {
		t.Fatalf(
			"compaction start = %d, want at most two turns kept",
			preparation.Compaction.StartSequence,
		)
	}
}

// TestCompactSessionRetainsHalfOfHistory 验证主动压缩按历史自身比例保留。
//
// 回归：窗口远大于历史时，按窗口比例保留会只压得动最旧的一组消息，摘要反而
// 比被替换的历史更长，压缩永远失败。
func TestCompactSessionRetainsRecentTail(t *testing.T) {
	t.Parallel()

	model := &summaryModel{
		response: domain.LLMResponse{
			Message: domain.Message{
				Role:  domain.RoleAssistant,
				Parts: []domain.ContentPart{domain.TextPart{Text: structuredSummary()}},
			},
			StopReason: domain.LLMStopReasonEndTurn,
		},
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	// 一百万窗口下，窗口比例保留要求 16 万 token，历史永远追不上。
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})

	messages := make([]domain.Message, 0, 10)
	for index := 0; index < 10; index++ {
		messages = append(messages, domain.Message{
			ID:           fmt.Sprintf("turn-%d", index+1),
			Sequence:     int64(index + 1),
			TurnSequence: uint64(index + 1),
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{
				Text: strings.Repeat("x", 4_000),
			}},
		})
	}

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if preparation.CompactionError != nil {
		t.Fatalf("CompactionError = %v", preparation.CompactionError)
	}
	if preparation.Compaction == nil {
		t.Fatal("Compaction = nil, want a checkpoint")
	}
	// 保留最近两成历史：10 条里留下来 2 条，压掉 8 条。
	if got := len(preparation.Compaction.ShadowedMessageIDs); got != 8 {
		t.Fatalf(
			"shadowed = %d, want 8 of the 10 messages",
			got,
		)
	}
}

// TestCompactSessionSkipsHistoryTooSmallToCompress 验证可压缩部分低于摘要开销时
// 直接跳过，不去调用摘要模型，也不报错。
func TestCompactSessionSkipsHistoryTooSmallToCompress(t *testing.T) {
	t.Parallel()

	model := &summaryModel{}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})

	messages := []domain.Message{
		{
			ID:           "turn-1",
			Sequence:     1,
			TurnSequence: 1,
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{
				Text: strings.Repeat("a", 2_000),
			}},
		},
		{
			ID:           "turn-2",
			Sequence:     2,
			TurnSequence: 2,
			Role:         domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{
				Text: strings.Repeat("b", 2_000),
			}},
		},
		{
			ID:           "turn-3",
			Sequence:     3,
			TurnSequence: 3,
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: "current"}},
		},
	}

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if preparation.Compaction != nil {
		t.Fatal("Compaction != nil, want tiny history to be skipped")
	}
	if len(model.requests) != 0 {
		t.Fatalf("summarizer called %d times, want 0", len(model.requests))
	}
}

// TestCompactSessionSkipsWithoutErrorWhenSummaryIsNotSmaller 验证主动压缩没有
// 收益时静默返回，不把「摘要不比历史小」当成失败抛给用户。
func TestCompactSessionSkipsWithoutErrorWhenSummaryIsNotSmaller(t *testing.T) {
	t.Parallel()

	// 摘要比被替换的历史还长：压缩不会让上下文变小。
	verbose := strings.Repeat("- filler line for the checkpoint\n", 800)
	model := &summaryModel{
		response: domain.LLMResponse{
			Message: domain.Message{
				Role:  domain.RoleAssistant,
				Parts: []domain.ContentPart{domain.TextPart{Text: verbose}},
			},
			StopReason: domain.LLMStopReasonEndTurn,
		},
	}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})

	messages := make([]domain.Message, 0, 6)
	for index := 0; index < 6; index++ {
		messages = append(messages, domain.Message{
			ID:           fmt.Sprintf("turn-%d", index+1),
			Sequence:     int64(index + 1),
			TurnSequence: uint64(index + 1),
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: strings.Repeat("x", 4_000)}},
		})
	}

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("CompactSession() error = %v, want a silent skip", err)
	}
	if preparation.Compaction != nil {
		t.Fatal("Compaction != nil, want no checkpoint")
	}
	if preparation.CompactionError != nil {
		t.Fatalf("CompactionError = %v, want nil so the UI reports no history", preparation.CompactionError)
	}
	if len(model.requests) != 1 {
		t.Fatalf("summarizer calls = %d, want 1", len(model.requests))
	}
}

// TestCompactSessionSkipsWhenOnlyLatestMessageWouldRemain 验证按保留比例算下来
// 只剩最后一条消息时不压缩，也不报错。
func TestCompactSessionSkipsWhenOnlyLatestMessageWouldRemain(t *testing.T) {
	t.Parallel()

	model := &summaryModel{}
	summarizer := NewLLMSummarizer(model, "summary-model")
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000_000,
		MaxOutputTokens: 32_000,
	})

	// 五条同规模消息：历史的两成正好等于最后一条，压完等于把历史全换成摘要。
	messages := make([]domain.Message, 0, 5)
	for index := 0; index < 5; index++ {
		messages = append(messages, domain.Message{
			ID:           fmt.Sprintf("turn-%d", index+1),
			Sequence:     int64(index + 1),
			TurnSequence: uint64(index + 1),
			Role:         domain.RoleUser,
			Parts:        []domain.ContentPart{domain.TextPart{Text: strings.Repeat("x", 16_000)}},
		})
	}

	preparation, err := manager.CompactSession(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		summarizer,
	)
	if err != nil {
		t.Fatalf("CompactSession() error = %v, want a silent skip", err)
	}
	if preparation.Compaction != nil {
		t.Fatal("Compaction != nil, want no checkpoint")
	}
	if preparation.CompactionError != nil {
		t.Fatalf("CompactionError = %v, want nil", preparation.CompactionError)
	}
	if len(model.requests) != 0 {
		t.Fatalf("summarizer calls = %d, want 0", len(model.requests))
	}
}
