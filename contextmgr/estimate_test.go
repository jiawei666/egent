package contextmgr

import (
	"encoding/json"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestEstimateIgnoresReasoningContent 验证推理正文不计入请求估算。
//
// ReasoningPart.Content 只用于展示，两个适配器回传时只使用 ProviderData，
// 把它算进预算会让推理密集的历史被明显高估。
func TestEstimateIgnoresReasoningContent(t *testing.T) {
	t.Parallel()

	providerData := json.RawMessage(`{"id":"rs_1","type":"reasoning","encrypted_content":"abc"}`)
	short := domain.Message{
		Role: domain.RoleAssistant,
		Parts: []domain.ContentPart{domain.ReasoningPart{
			Content:      "short thought",
			Provider:     "openai",
			ProviderData: providerData,
		}},
	}
	long := domain.Message{
		Role: domain.RoleAssistant,
		Parts: []domain.ContentPart{domain.ReasoningPart{
			Content:      "very long thought",
			Provider:     "openai",
			ProviderData: providerData,
		}},
	}
	withoutReasoning := domain.Message{
		Role:  domain.RoleAssistant,
		Parts: []domain.ContentPart{domain.TextPart{Text: "x"}},
	}

	estimator := newTokenEstimator()
	if got, want := estimator.estimateMessages([]domain.Message{long}), estimator.estimateMessages([]domain.Message{short}); got != want {
		t.Fatalf("reasoning estimate = %d, want %d: content must not be counted", got, want)
	}

	reasoningOnly := estimator.estimateMessages([]domain.Message{short})
	textOnly := estimator.estimateMessages([]domain.Message{withoutReasoning})
	if reasoningOnly <= textOnly {
		t.Fatalf("reasoning estimate = %d, want > %d from provider data alone", reasoningOnly, textOnly)
	}
}

// TestEstimateCountsReasoningProviderData 验证只有 ProviderData 参与估算。
func TestEstimateCountsReasoningProviderData(t *testing.T) {
	t.Parallel()

	estimator := newTokenEstimator()
	message := func(data string) domain.Message {
		return domain.Message{
			Role: domain.RoleAssistant,
			Parts: []domain.ContentPart{domain.ReasoningPart{
				ProviderData: json.RawMessage(data),
			}},
		}
	}
	small := estimator.estimateMessages([]domain.Message{message(`{"id":"a"}`)})
	large := estimator.estimateMessages([]domain.Message{message(
		`{"id":"a","encrypted_content":"` + string(make([]byte, 400)) + `"}`,
	)})
	if large <= small {
		t.Fatalf("provider data estimate = %d, want > %d", large, small)
	}
}
