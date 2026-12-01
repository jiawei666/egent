package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TestReActAgentRetriesRetryableModelError 验证临时模型错误会重试直到成功。
func TestReActAgentRetriesRetryableModelError(t *testing.T) {
	t.Parallel()

	const wantAttempts = 3
	calls := 0
	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			calls++
			if calls < wantAttempts {
				return domain.LLMResponse{}, fmt.Errorf(
					"temporary provider error: %w",
					apperrors.ErrLLMRetryable,
				)
			}
			return textResponse("finished"), nil
		},
	}
	reActAgent := newModelRetryTestAgent(t, model, false)

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-model-retry",
		Messages: []domain.Message{userMessage("finish")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if calls != wantAttempts {
		t.Fatalf("model calls = %d, want %d", calls, wantAttempts)
	}
	if got := messageText(result.Message); got != "finished" {
		t.Fatalf("result text = %q, want finished", got)
	}
}

// TestReActAgentStopsModelRetryAtLimit 验证连续临时错误只尝试三次。
func TestReActAgentStopsModelRetryAtLimit(t *testing.T) {
	t.Parallel()

	const wantAttempts = 3
	calls := 0
	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			calls++
			return domain.LLMResponse{}, fmt.Errorf(
				"temporary provider error: %w",
				apperrors.ErrLLMRetryable,
			)
		},
	}
	reActAgent := newModelRetryTestAgent(t, model, false)

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-model-retry-limit",
		Messages: []domain.Message{userMessage("fail")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	_, err = stream.Wait(context.Background())
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("Wait() error = %v, want retryable provider error", err)
	}
	if calls != wantAttempts {
		t.Fatalf("model calls = %d, want %d", calls, wantAttempts)
	}
}

// TestReActAgentEmitsModelRetryEvent 验证真正重试前会发布带尝试信息的重试事件。
func TestReActAgentEmitsModelRetryEvent(t *testing.T) {
	t.Parallel()

	calls := 0
	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			calls++
			if calls == 1 {
				return domain.LLMResponse{}, fmt.Errorf(
					"temporary provider error: %w",
					apperrors.ErrLLMRetryable,
				)
			}
			return textResponse("finished"), nil
		},
	}
	reActAgent := newModelRetryTestAgent(t, model, false)

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-model-retry-event",
		Messages: []domain.Message{userMessage("finish")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}

	var retries []domain.ModelRetry
	turnCompleted := false
	for {
		event, err := stream.Recv(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Recv() error = %v", err)
		}
		switch event.Type {
		case domain.EventModelRetry:
			if event.Retry == nil {
				t.Fatal("model retry event has nil retry data")
			}
			if event.StepIndex != 1 {
				t.Fatalf("retry event step = %d, want 1", event.StepIndex)
			}
			retries = append(retries, *event.Retry)
		case domain.EventTurnCompleted:
			turnCompleted = true
		}
	}

	if len(retries) != 1 {
		t.Fatalf("retry events = %d, want 1", len(retries))
	}
	retry := retries[0]
	if retry.Attempt != 2 || retry.MaxAttempts != 3 {
		t.Fatalf(
			"retry attempt = %d/%d, want 2/3",
			retry.Attempt,
			retry.MaxAttempts,
		)
	}
	if retry.Delay != 100*time.Millisecond {
		t.Fatalf("retry delay = %s, want 100ms", retry.Delay)
	}
	if retry.Err == nil ||
		!strings.Contains(retry.Err.Error(), "temporary provider error") {
		t.Fatalf("retry error = %v, want previous provider error", retry.Err)
	}
	if !turnCompleted {
		t.Fatal("turn did not complete after retry")
	}
}

// TestReActAgentDoesNotRetryPermanentModelError 验证不可重试错误直接失败。
func TestReActAgentDoesNotRetryPermanentModelError(t *testing.T) {
	t.Parallel()

	calls := 0
	model := &fakeLLM{
		generate: func(
			context.Context,
			domain.LLMRequest,
		) (domain.LLMResponse, error) {
			calls++
			return domain.LLMResponse{}, errors.New("invalid request")
		},
	}
	reActAgent := newModelRetryTestAgent(t, model, false)

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-model-no-retry",
		Messages: []domain.Message{userMessage("fail")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err == nil {
		t.Fatal("Wait() error = nil, want invalid request error")
	}
	if calls != 1 {
		t.Fatalf("model calls = %d, want 1", calls)
	}
}

// TestReActAgentDoesNotRetryAfterStreamingDelta 验证已输出增量后不重放流式请求。
func TestReActAgentDoesNotRetryAfterStreamingDelta(t *testing.T) {
	t.Parallel()

	calls := 0
	deltas := 0
	model := &fakeLLM{
		stream: func(
			_ context.Context,
			_ domain.LLMRequest,
			onDelta domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			calls++
			if err := onDelta(domain.LLMDelta{Text: "partial"}); err != nil {
				return domain.LLMResponse{}, err
			}
			return domain.LLMResponse{}, fmt.Errorf(
				"temporary stream error: %w",
				apperrors.ErrLLMRetryable,
			)
		},
	}
	reActAgent := newModelRetryTestAgent(t, model, true)

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-model-stream-retry",
		Messages: []domain.Message{userMessage("stream")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	for {
		event, err := stream.Recv(context.Background())
		if errors.Is(err, context.Canceled) {
			t.Fatal("event stream was canceled unexpectedly")
		}
		if err != nil {
			break
		}
		if event.Type == domain.EventModelDelta {
			deltas++
		}
	}
	if calls != 1 {
		t.Fatalf("model calls = %d, want 1", calls)
	}
	if deltas != 1 {
		t.Fatalf("model deltas = %d, want 1", deltas)
	}
}

// TestCallModelWithRetryStopsWhenContextIsCanceled 验证取消后不再继续尝试。
func TestCallModelWithRetryStopsWhenContextIsCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	_, err := callModelWithRetry(
		ctx,
		func(
			context.Context,
			domain.LLMRequest,
			domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			calls++
			cancel()
			return domain.LLMResponse{}, fmt.Errorf(
				"temporary provider error: %w",
				apperrors.ErrLLMRetryable,
			)
		},
		domain.LLMRequest{},
		nil,
		nil,
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("callModelWithRetry() error = %v, want context.Canceled", err)
	}
	if calls != 1 {
		t.Fatalf("model calls = %d, want 1", calls)
	}
}

// newModelRetryTestAgent 创建用于模型重试测试的 Agent。
func newModelRetryTestAgent(
	t *testing.T,
	model domain.LLM,
	streaming bool,
) *ReActAgent {
	t.Helper()

	reActAgent, err := NewReActAgent(ReActConfig{
		Name:           "retry-worker",
		Model:          model,
		ContextManager: newTestContextManager(t),
		Streaming:      streaming,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	return reActAgent
}
