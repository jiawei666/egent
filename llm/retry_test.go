package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TestClassifyLLMRequestErrorByStatusCode 验证状态码分类规则。
func TestClassifyLLMRequestErrorByStatusCode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		// name 是测试用例名称。
		name string
		// statusCode 是提供商返回的 HTTP 状态码。
		statusCode int
		// retryable 表示错误是否应被标记为可重试。
		retryable bool
	}{
		{name: "request timeout", statusCode: http.StatusRequestTimeout, retryable: true},
		{name: "conflict", statusCode: http.StatusConflict, retryable: true},
		{name: "rate limited", statusCode: http.StatusTooManyRequests, retryable: true},
		{name: "server error", statusCode: http.StatusInternalServerError, retryable: true},
		{name: "bad request", statusCode: http.StatusBadRequest, retryable: false},
		{name: "unauthorized", statusCode: http.StatusUnauthorized, retryable: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			original := errors.New("provider error")
			err := classifyLLMRequestError(
				context.Background(),
				original,
				testCase.statusCode,
			)
			if got := errors.Is(err, apperrors.ErrLLMRetryable); got != testCase.retryable {
				t.Fatalf(
					"retryable = %t, want %t for status %d",
					got,
					testCase.retryable,
					testCase.statusCode,
				)
			}
			if !errors.Is(err, original) {
				t.Fatalf("classifyLLMRequestError() lost original error: %v", err)
			}
		})
	}
}

// TestClassifyLLMRequestErrorForTransportFailure 验证连接中断属于可重试错误。
func TestClassifyLLMRequestErrorForTransportFailure(t *testing.T) {
	t.Parallel()

	transportErr := fmt.Errorf(
		"request failed: %w",
		&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection reset")},
	)
	err := classifyLLMRequestError(context.Background(), transportErr, 0)
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("transport error = %v, want retryable", err)
	}

	incompleteErr := classifyLLMRequestError(
		context.Background(),
		io.ErrUnexpectedEOF,
		0,
	)
	if !errors.Is(incompleteErr, apperrors.ErrLLMRetryable) {
		t.Fatalf("incomplete stream error = %v, want retryable", incompleteErr)
	}
}

// TestClassifyLLMRequestErrorPreservesCancellation 验证取消和截止时间不重试。
func TestClassifyLLMRequestErrorPreservesCancellation(t *testing.T) {
	t.Parallel()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	deadlineCtx, deadlineCancel := context.WithDeadline(
		context.Background(),
		time.Now().Add(-time.Second),
	)
	defer deadlineCancel()

	cases := []struct {
		// ctx 是调用方传入的上下文。
		ctx context.Context
		// original 是模型调用返回的错误。
		original error
	}{
		{ctx: canceledCtx, original: context.Canceled},
		{ctx: deadlineCtx, original: context.DeadlineExceeded},
	}
	for _, testCase := range cases {
		err := classifyLLMRequestError(testCase.ctx, testCase.original, 0)
		if errors.Is(err, apperrors.ErrLLMRetryable) {
			t.Fatalf("%v was marked retryable", testCase.original)
		}
		if !errors.Is(err, testCase.original) {
			t.Fatalf(
				"classifyLLMRequestError() = %v, want %v",
				err,
				testCase.original,
			)
		}
	}
}

// TestClassifyLLMRequestErrorRetriesURLTimeout 验证底层网络超时同时匹配
// context.DeadlineExceeded 时，只要调用方上下文仍有效就会重试。
func TestClassifyLLMRequestErrorRetriesURLTimeout(t *testing.T) {
	t.Parallel()

	requestErr := &url.Error{
		Op:  "Post",
		URL: "https://example.test/v1/responses",
		Err: &urlTimeoutError{},
	}
	if !errors.Is(requestErr, context.DeadlineExceeded) {
		t.Fatal("test error does not match context.DeadlineExceeded")
	}

	err := classifyLLMRequestError(context.Background(), requestErr, 0)
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("network timeout = %v, want retryable", err)
	}

	expiredCtx, cancel := context.WithDeadline(
		context.Background(),
		time.Now().Add(-time.Second),
	)
	defer cancel()
	err = classifyLLMRequestError(expiredCtx, requestErr, 0)
	if errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("expired context timeout = %v, want non-retryable", err)
	}
}

// urlTimeoutError 模拟 http.Client 返回的可匹配上下文截止时间的网络超时。
type urlTimeoutError struct{}

// Error 返回超时错误信息。
func (e *urlTimeoutError) Error() string {
	return "i/o timeout"
}

// Timeout 表示这是一次超时。
func (e *urlTimeoutError) Timeout() bool {
	return true
}

// Temporary 表示错误可能是临时的。
func (e *urlTimeoutError) Temporary() bool {
	return true
}

// Is 模拟标准库网络超时同时匹配 context.DeadlineExceeded 的行为。
func (e *urlTimeoutError) Is(target error) bool {
	return target == context.DeadlineExceeded
}

// TestOpenAIClientDisablesSDKRetryAndMarksServerError 验证 OpenAI 客户端只请求
// 一次，并把 5xx 错误归一化为可重试错误。
func TestOpenAIClientDisablesSDKRetryAndMarksServerError(t *testing.T) {
	var requests atomic.Int32
	server := newProviderErrorServer(t, &requests, `{
		"error": {
			"message": "temporary failure",
			"type": "server_error"
		}
	}`)
	restoreLLMConfig(t, config.ProviderOpenAI, server.URL)

	client, err := NewOpenAI()
	if err != nil {
		t.Fatalf("NewOpenAI() error = %v", err)
	}
	_, err = client.Generate(context.Background(), retryTestRequest())
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("Generate() error = %v, want retryable", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("HTTP requests = %d, want 1", got)
	}
}

// TestAnthropicClientDisablesSDKRetryAndMarksServerError 验证 Anthropic 客户端
// 只请求一次，并把 5xx 错误归一化为可重试错误。
func TestAnthropicClientDisablesSDKRetryAndMarksServerError(t *testing.T) {
	var requests atomic.Int32
	server := newProviderErrorServer(t, &requests, `{
		"type": "error",
		"error": {
			"type": "api_error",
			"message": "temporary failure"
		}
	}`)
	restoreLLMConfig(t, config.ProviderAnthropic, server.URL)

	client, err := NewAnthropic()
	if err != nil {
		t.Fatalf("NewAnthropic() error = %v", err)
	}
	_, err = client.Generate(context.Background(), retryTestRequest())
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatalf("Generate() error = %v, want retryable", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("HTTP requests = %d, want 1", got)
	}
}

// newProviderErrorServer 创建固定返回 500 的测试服务器。
func newProviderErrorServer(
	t *testing.T,
	requests *atomic.Int32,
	body string,
) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		_ *http.Request,
	) {
		requests.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusInternalServerError)
		if _, err := io.WriteString(writer, body); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// restoreLLMConfig 设置测试模型配置，并在测试结束后恢复。
func restoreLLMConfig(t *testing.T, provider config.Provider, baseURL string) {
	t.Helper()

	previous := config.Default
	config.Default.LLM = config.LLM{
		Provider: provider,
		Model:    "test-model",
		APIKey:   "test-key",
		BaseURL:  baseURL,
	}
	t.Cleanup(func() {
		config.Default = previous
	})
}

// retryTestRequest 构造用于提供商错误测试的最小请求。
func retryTestRequest() domain.LLMRequest {
	return domain.LLMRequest{
		Model:     "test-model",
		MaxTokens: 1024,
		Messages: []domain.Message{{
			Role:  domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{Text: "hello"}},
		}},
	}
}
