// Package apperrors 定义可跨包识别和匹配的哨兵错误。
package apperrors

import "errors"

var (
	// ErrContextInvalidLimits 表示模型上下文窗口或输出 token 上限无效。
	ErrContextInvalidLimits = errors.New("context: invalid model limits")
	// ErrContextBudgetExceeded 表示请求即使裁剪后仍超过模型输入预算。
	ErrContextBudgetExceeded = errors.New("context: budget exceeded")
)
