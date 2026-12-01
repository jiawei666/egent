package apperrors

import "errors"

// ErrLLMRetryable 表示模型请求错误属于临时故障，可由调用方重试。
var ErrLLMRetryable = errors.New("llm: retryable request error")
