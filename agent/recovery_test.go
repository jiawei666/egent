package agent

import (
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestShouldContinueWithModelStopReasons 验证哪些停止原因会交给模型继续决策。
func TestShouldContinueWithModelStopReasons(t *testing.T) {
	t.Parallel()

	cases := map[domain.LLMStopReason]bool{
		domain.LLMStopReasonMaxTokens:     true,
		domain.LLMStopReasonInvalidOutput: true,
		domain.LLMStopReasonPause:         true,
		domain.LLMStopReasonOther:         true,
		domain.LLMStopReasonEndTurn:       false,
		domain.LLMStopReasonToolCalls:     false,
		domain.LLMStopReasonStopSequence:  false,
		domain.LLMStopReasonRefusal:       false,
	}
	for reason, want := range cases {
		t.Run(string(reason), func(t *testing.T) {
			if got := shouldContinueWithModel(reason); got != want {
				t.Fatalf(
					"shouldContinueWithModel(%q) = %t, want %t",
					reason,
					got,
					want,
				)
			}
		})
	}
}
