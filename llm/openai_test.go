package llm

import (
	"testing"

	"github.com/jiawei666/egent/domain"
	"github.com/openai/openai-go/v3/shared"
)

// TestOpenAIParamsRequestsReasoningSummary 验证推理摘要级别会进入请求参数。
func TestOpenAIParamsRequestsReasoningSummary(t *testing.T) {
	client := &OpenAI{
		model:            "test-model",
		reasoningSummary: "auto",
	}
	params, err := client.params(domain.LLMRequest{
		Messages: []domain.Message{
			{
				Role:  domain.RoleUser,
				Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}
	if params.Reasoning.Summary != shared.ReasoningSummaryAuto {
		t.Fatalf(
			"reasoning summary = %q, want auto",
			params.Reasoning.Summary,
		)
	}
}

// TestOpenAIParamsCanDisableReasoningSummary 验证关闭时不再发送推理摘要参数。
func TestOpenAIParamsCanDisableReasoningSummary(t *testing.T) {
	client := &OpenAI{
		model:            "test-model",
		reasoningSummary: "off",
	}
	params, err := client.params(domain.LLMRequest{
		Messages: []domain.Message{
			{
				Role:  domain.RoleUser,
				Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("params() error = %v", err)
	}
	if params.Reasoning.Summary != "" {
		t.Fatalf(
			"reasoning summary = %q, want empty",
			params.Reasoning.Summary,
		)
	}
}
