package contextmgr

import (
	"context"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestPrepareRequestUsesPerCallLimits 验证调用传入的窗口覆盖创建管理器时的配置。
func TestPrepareRequestUsesPerCallLimits(t *testing.T) {
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})

	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{
			Model:     "switch-target",
			Messages:  []domain.Message{userMessage("hello")},
			MaxTokens: 512,
		},
		domain.ModelLimits{ContextWindow: 200_000, MaxOutputTokens: 4_000},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if got := preparation.Budget.ContextWindow; got != 200_000 {
		t.Fatalf("context window = %d, want 200000 from the per-call limits", got)
	}
	if got := preparation.Budget.InputLimit; got <= 10_000-512 {
		t.Fatalf("input limit = %d, want a budget derived from the larger window", got)
	}
}

// TestEmptyLimitsFallBackToManagerConfig 验证零值限制沿用创建时的配置。
func TestEmptyLimitsFallBackToManagerConfig(t *testing.T) {
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})

	preparation, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: []domain.Message{userMessage("hello")}},
		domain.ModelLimits{},
		nil,
	)
	if err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if got := preparation.Budget.ContextWindow; got != 10_000 {
		t.Fatalf("context window = %d, want the manager config window 10000", got)
	}
}

// TestLimitsChangeResetsEstimation 验证切换模型限制后重置估算校准。
func TestLimitsChangeResetsEstimation(t *testing.T) {
	manager := newTestManager(t, domain.ModelLimits{
		ContextWindow:   10_000,
		MaxOutputTokens: 2_000,
	})
	limits := domain.ModelLimits{ContextWindow: 10_000, MaxOutputTokens: 2_000}

	if _, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: []domain.Message{userMessage("hello")}},
		limits,
		nil,
	); err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	manager.ObserveUsage(100, domain.LLMUsage{InputTokens: 200})
	if scale := manager.estimator.scale; scale == 1 {
		t.Fatalf("scale = %v, want a calibrated value before switching", scale)
	}

	if _, err := manager.PrepareRequestWithCompaction(
		context.Background(),
		domain.LLMRequest{Messages: []domain.Message{userMessage("hello")}},
		domain.ModelLimits{ContextWindow: 200_000, MaxOutputTokens: 4_000},
		nil,
	); err != nil {
		t.Fatalf("PrepareRequestWithCompaction() error = %v", err)
	}
	if scale := manager.estimator.scale; scale != 1 {
		t.Fatalf("scale = %v, want 1 after switching models", scale)
	}
}
