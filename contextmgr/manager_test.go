package contextmgr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TestPrepareRequestUsesModelWindowAndOutputReserve 验证输入预算使用模型窗口并扣除输出预留。
func TestPrepareRequestUsesModelWindowAndOutputReserve(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{
			Messages:  []domain.Message{userMessage("hello")},
			MaxTokens: 512,
		},
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}

	if got := preparation.Budget.ContextWindow; got != 10_000 {
		t.Fatalf("context window = %d, want 10000", got)
	}
	if got := preparation.Budget.OutputReserve; got != 512 {
		t.Fatalf("output reserve = %d, want 512", got)
	}
	if got := preparation.Budget.InputLimit; got != 9_488 {
		t.Fatalf("input limit = %d, want 9488", got)
	}
	if got := preparation.Budget.TargetInputTokens; got != 7_500 {
		t.Fatalf("target input tokens = %d, want 7500", got)
	}
	if got := preparation.Request.MaxTokens; got != 512 {
		t.Fatalf("request max tokens = %d, want 512", got)
	}
}

// TestPrepareRequestCountsRuntimeContext 验证运行时上下文会计入固定输入预算。
func TestPrepareRequestCountsRuntimeContext(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	request := domain.LLMRequest{
		InitialInstruction: "system",
		Messages:           []domain.Message{userMessage("hello")},
		MaxTokens:          512,
	}
	withoutContext, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		request,
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}

	request.RuntimeContext = strings.Repeat("运行上下文", 200)
	withContext, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		request,
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() with context error = %v", err)
	}
	if withContext.EstimatedInputTokens <= withoutContext.EstimatedInputTokens {
		t.Fatalf(
			"runtime context was not counted: without=%d with=%d",
			withoutContext.EstimatedInputTokens,
			withContext.EstimatedInputTokens,
		)
	}
	if withContext.Request.RuntimeContext != request.RuntimeContext {
		t.Fatal("runtime context was not preserved in the prepared request")
	}
}

// TestPrepareRequestUsesModelMaximumWhenOutputIsUnset 验证未指定输出 token 时使用模型最大值。
func TestPrepareRequestUsesModelMaximumWhenOutputIsUnset(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{
			Messages: []domain.Message{userMessage("hello")},
		},
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if got := preparation.Budget.OutputReserve; got != 2_000 {
		t.Fatalf("output reserve = %d, want 2000", got)
	}
	if got := preparation.Request.MaxTokens; got != 2_000 {
		t.Fatalf("request max tokens = %d, want 2000", got)
	}
}

// TestPrepareRequestRejectsOutputAboveModelMaximum 验证输出上限超过模型上限时拒绝请求。
func TestPrepareRequestRejectsOutputAboveModelMaximum(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	_, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{
			Messages:  []domain.Message{userMessage("hello")},
			MaxTokens: 2_001,
		},
		domain.ModelLimits{},
		nil,
	)
	if !errors.Is(err, apperrors.ErrContextInvalidLimits) {
		t.Fatalf("PrepareRequestWithCompaction() error = %v, want ErrContextInvalidLimits", err)
	}
}

// TestNewManagerRequiresModelLimits 验证创建管理器时要求有效的模型窗口和输出限制。
func TestNewManagerRequiresModelLimits(t *testing.T) {
	t.Parallel()

	_, err := NewManager(Config{})
	if !errors.Is(err, apperrors.ErrContextInvalidLimits) {
		t.Fatalf("NewManager() error = %v, want ErrContextInvalidLimits", err)
	}
}

// TestNewManagerDefaultsSummaryMaxTokens 验证摘要 token 上限使用默认值。
func TestNewManagerDefaultsSummaryMaxTokens(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	if manager.config.SummaryMaxTokens != DefaultSummaryMaxTokens {
		t.Fatalf(
			"SummaryMaxTokens = %d, want %d",
			manager.config.SummaryMaxTokens,
			DefaultSummaryMaxTokens,
		)
	}
}

// TestNewManagerRejectsNegativeSummaryMaxTokens 验证负的摘要 token 上限会被拒绝。
func TestNewManagerRejectsNegativeSummaryMaxTokens(t *testing.T) {
	t.Parallel()

	_, err := NewManager(Config{
		Model: domain.ModelLimits{
			ContextWindow:   10_000,
			MaxOutputTokens: 2_000,
		},
		SummaryMaxTokens: -1,
	})
	if err == nil {
		t.Fatal("NewManager() error = nil, want negative summary max tokens error")
	}
}

// TestAdmitToolResultBoundsContent 验证工具结果按字节上限截断并保留原始大小。
func TestAdmitToolResultBoundsContent(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	content := strings.Repeat("a", 4_096) + strings.Repeat("中", 512)
	admission := manager.AdmitToolResult(
		domain.ToolCallPart{Name: "bash"},
		domain.ToolResult{Content: content},
	)
	if !admission.Truncated {
		t.Fatal("Truncated = false, want true")
	}
	if admission.OriginalBytes != len(content) {
		t.Fatalf("OriginalBytes = %d, want %d", admission.OriginalBytes, len(content))
	}
	if admission.RetainedBytes > 512 {
		t.Fatalf("RetainedBytes = %d, want <= 512", admission.RetainedBytes)
	}
	if !utf8.ValidString(admission.Result.Content) {
		t.Fatal("truncated content is not valid UTF-8")
	}
	if !strings.Contains(admission.Result.Content, "result truncated") {
		t.Fatal("truncated content has no truncation marker")
	}
}

// TestPrepareRequestClipsToolResultsWithoutMutatingHistory 验证裁剪不修改调用方历史。
func TestPrepareRequestClipsToolResultsWithoutMutatingHistory(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   100_000,
		MaxOutputTokens: 4_000,
	})
	original := strings.Repeat("x", 8_192)
	messages := []domain.Message{toolResultMessage("call-1", original)}

	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if preparation.TruncatedResults != 1 {
		t.Fatalf("TruncatedResults = %d, want 1", preparation.TruncatedResults)
	}
	if preparation.TruncatedBytes == 0 {
		t.Fatal("TruncatedBytes = 0, want > 0")
	}

	part, ok := preparation.Request.Messages[0].Parts[0].(domain.ToolResultPart)
	if !ok {
		t.Fatalf("part type = %T, want domain.ToolResultPart", preparation.Request.Messages[0].Parts[0])
	}
	if part.Content == original {
		t.Fatal("prepared tool result was not clipped")
	}
	historyPart := messages[0].Parts[0].(domain.ToolResultPart)
	if historyPart.Content != original {
		t.Fatal("input message history was mutated")
	}
}

// TestPrepareRequestDropsOldMessages 验证预算不足时从旧到新丢弃消息。
func TestPrepareRequestDropsOldMessages(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   2_000,
		MaxOutputTokens: 100,
	})
	manager.config.TriggerRatio = 0.5
	manager.config.HeadroomRatio = 0.1
	manager.config.RetainRatio = 0.1

	messages := []domain.Message{
		userMessage(strings.Repeat("a", 3_000)),
		userMessage(strings.Repeat("b", 1_000)),
		userMessage("latest question"),
	}
	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: messages},
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if preparation.DroppedMessages != 1 {
		t.Fatalf("DroppedMessages = %d, want 1", preparation.DroppedMessages)
	}
	if len(preparation.Request.Messages) != 2 {
		t.Fatalf("request messages = %d, want 2", len(preparation.Request.Messages))
	}
	if got := messageText(preparation.Request.Messages[1]); got != "latest question" {
		t.Fatalf("request message = %q, want latest question", got)
	}
}

// TestGroupMessagesKeepsToolCallWithResults 验证工具调用与工具结果被归入同一组。
func TestGroupMessagesKeepsToolCallWithResults(t *testing.T) {
	t.Parallel()

	messages := []domain.Message{
		{
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.ToolCallPart{CallID: "call-1", Name: "bash"},
			},
		},
		toolResultMessage("call-1", "one"),
		toolResultMessage("call-1", "two"),
		userMessage("next"),
	}
	groups := groupMessages(messages, newTokenEstimator())
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	if groups[0].start != 0 || groups[0].end != 3 {
		t.Fatalf("tool group = [%d,%d), want [0,3)", groups[0].start, groups[0].end)
	}
	if groups[1].start != 3 || groups[1].end != 4 {
		t.Fatalf("user group = [%d,%d), want [3,4)", groups[1].start, groups[1].end)
	}
}

// TestProjectMessagesDropsToolCallAndResultsAsOneGroup 验证投影不会拆散工具调用组。
func TestProjectMessagesDropsToolCallAndResultsAsOneGroup(t *testing.T) {
	t.Parallel()

	messages := []domain.Message{
		{
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.ToolCallPart{
					CallID:    "call-old",
					Name:      "bash",
					Arguments: []byte(`{"command":"` + strings.Repeat("x", 2_000) + `"}`),
				},
			},
		},
		toolResultMessage("call-old", strings.Repeat("y", 2_000)),
		userMessage("latest"),
	}
	projected, stats, err := projectMessages(
		messages,
		0,
		actualUsage{},
		Budget{
			InputLimit:        100,
			TargetInputTokens: 50,
			RetainTokens:      1,
		},
		newTokenEstimator(),
	)
	if err != nil {
		t.Fatalf("projectMessages() error = %v", err)
	}
	if stats.DroppedMessages != 2 {
		t.Fatalf("DroppedMessages = %d, want 2", stats.DroppedMessages)
	}
	if len(projected) != 1 || projected[0].Role != domain.RoleUser {
		t.Fatalf("projected = %#v, want only latest user message", projected)
	}
}

// TestPrepareRequestFailsWhenLatestGroupExceedsBudget 验证最新消息组超预算时返回错误。
func TestPrepareRequestFailsWhenLatestGroupExceedsBudget(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   1_000,
		MaxOutputTokens: 100,
	})
	_, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{
			Messages: []domain.Message{userMessage(strings.Repeat("a", 10_000))},
		},
		domain.ModelLimits{},
		nil,
	)
	if !errors.Is(err, apperrors.ErrContextBudgetExceeded) {
		t.Fatalf("PrepareRequestWithCompaction() error = %v, want ErrContextBudgetExceeded", err)
	}
}

// TestObserveUsageCalibratesEstimates 验证真实用量会平滑校准 token 估计。
func TestObserveUsageCalibratesEstimates(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	request := domain.LLMRequest{
		Messages: []domain.Message{userMessage(strings.Repeat("hello ", 100))},
	}
	before, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		request,
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	manager.ObserveUsage(before.EstimatedInputTokens, domain.LLMUsage{
		InputTokens: before.EstimatedInputTokens * 2,
	})
	after, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		request,
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if after.EstimatedInputTokens <= before.EstimatedInputTokens {
		t.Fatalf(
			"calibrated estimate = %d, want > %d",
			after.EstimatedInputTokens,
			before.EstimatedInputTokens,
		)
	}
}

// newTestManager 使用给定模型限制创建测试上下文管理器。
func newTestManager(t *testing.T, limits domain.ModelLimits) *Manager {
	t.Helper()
	manager, err := NewManager(Config{
		Model:              limits,
		TriggerRatio:       0.8,
		HeadroomRatio:      0.05,
		RetainRatio:        0.1,
		ToolResultMaxBytes: 512,
	})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	return manager
}

// userMessage 构造一条带文本的用户消息。
func userMessage(text string) domain.Message {
	return domain.Message{
		Role:  domain.RoleUser,
		Parts: []domain.ContentPart{domain.TextPart{Text: text}},
	}
}

// toolResultMessage 构造一条工具结果消息。
func toolResultMessage(callID, content string) domain.Message {
	return domain.Message{
		Role: domain.RoleTool,
		Parts: []domain.ContentPart{
			domain.ToolResultPart{CallID: callID, Content: content},
		},
	}
}

// messageText 拼接消息中的文本分段。
func messageText(message domain.Message) string {
	var text string
	for _, part := range message.Parts {
		if value, ok := part.(domain.TextPart); ok {
			text += value.Text
		}
	}
	return text
}
