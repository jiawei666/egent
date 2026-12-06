package contextmgr

import (
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestRequestInputTokensWithActualUsage 验证三种裁剪位置下的输入量：
// 没裁、裁进实际用量覆盖段、裁过覆盖边界。
func TestRequestInputTokensWithActualUsage(t *testing.T) {
	t.Parallel()

	estimator := newTokenEstimator()
	messages := []domain.Message{
		userMessage(strings.Repeat("a", 400)),
		userMessage(strings.Repeat("b", 400)),
		userMessage(strings.Repeat("c", 400)),
		userMessage("latest"),
	}
	covered := 3
	anchorTokens := 10_000
	actual := actualUsage{tokens: anchorTokens, coveredMessages: covered}

	tail := estimator.estimateMessages(messages[covered:])
	if got, want := requestInputTokens(estimator, messages, 0, 0, actual), anchorTokens+tail; got != want {
		t.Fatalf("cost(0) = %d, want %d (anchor plus every new message)", got, want)
	}

	droppedFirst := estimator.estimateMessages(messages[:1])
	if got, want := requestInputTokens(estimator, messages, 1, 0, actual), anchorTokens-droppedFirst+tail; got != want {
		t.Fatalf("cost(1) = %d, want %d (anchor minus the trimmed prefix)", got, want)
	}

	// 裁到锚边界时，锚覆盖段完整保留，剩余量恰好是「锚值 + 新增」。
	if got, want := requestInputTokens(estimator, messages, covered, 0, actual), anchorTokens+tail; got != want {
		t.Fatalf("cost(covered) = %d, want %d", got, want)
	}

	droppedTail := estimator.estimateMessages(messages[covered : covered+1])
	if got, want := requestInputTokens(estimator, messages, covered+1, 0, actual), anchorTokens+tail-droppedTail; got != want {
		t.Fatalf("cost(covered+1) = %d, want %d", got, want)
	}
}

// TestRequestInputTokensWithoutActualUsage 验证没有真实用量时回退到系统指令加全量估算。
func TestRequestInputTokensWithoutActualUsage(t *testing.T) {
	t.Parallel()

	estimator := newTokenEstimator()
	messages := []domain.Message{
		userMessage(strings.Repeat("a", 400)),
		userMessage("latest"),
	}
	if got, want := requestInputTokens(estimator, messages, 0, 500, actualUsage{}), 500+estimator.estimateMessages(messages); got != want {
		t.Fatalf("cost(0) = %d, want %d", got, want)
	}
	if got, want := requestInputTokens(estimator, messages, 1, 500, actualUsage{}), 500+estimator.estimateMessages(messages[1:]); got != want {
		t.Fatalf("cost(1) = %d, want %d", got, want)
	}
}
