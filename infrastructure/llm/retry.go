package llm

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"

	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// retryableLLMError 标记可重试的提供商错误，并保留原始错误链。
type retryableLLMError struct {
	// err 是提供商或传输层返回的原始错误。
	err error
}

// Error 返回原始错误信息。
func (e *retryableLLMError) Error() string {
	if e == nil || e.err == nil {
		return apperrors.ErrLLMRetryable.Error()
	}
	return e.err.Error()
}

// Unwrap 返回原始错误。
func (e *retryableLLMError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

// Is 让调用方通过哨兵错误识别可重试错误。
func (e *retryableLLMError) Is(target error) bool {
	return target == apperrors.ErrLLMRetryable
}

// markRetryableLLMError 给错误添加可重试标记。
func markRetryableLLMError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, apperrors.ErrLLMRetryable) {
		return err
	}
	return &retryableLLMError{err: err}
}

// classifyLLMRequestError 根据调用方上下文、HTTP 状态码或传输错误判断请求
// 能否重试。
func classifyLLMRequestError(
	ctx context.Context,
	err error,
	statusCode int,
) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	// Go 的网络超时也会匹配 context.DeadlineExceeded，因此必须先确认调用方
	// 自己的 context 是否已经结束，避免把真正的网络超时误判为轮次截止。
	if ctx != nil && ctx.Err() != nil {
		return err
	}

	retryable := false
	if statusCode > 0 {
		retryable = retryableHTTPStatus(statusCode)
	} else {
		retryable = retryableTransportError(err)
	}
	if !retryable {
		return err
	}
	return markRetryableLLMError(err)
}

// retryableHTTPStatus 报告 HTTP 状态码是否属于临时错误。
func retryableHTTPStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusRequestTimeout,
		http.StatusConflict,
		http.StatusTooManyRequests:
		return true
	}
	return statusCode >= http.StatusInternalServerError
}

// retryableTransportError 报告错误是否像可恢复的连接中断或网络故障。
func retryableTransportError(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var networkError net.Error
	return errors.As(err, &networkError)
}
