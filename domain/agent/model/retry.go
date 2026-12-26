package model

import "time"

// MaxAttempts 包含首次请求和后续重试。
const MaxAttempts = 3

// RetryDelay 只允许在尚未发布增量时重试临时错误。
func RetryDelay(attempt int, emitted, transient bool) (time.Duration, bool) {
	if !transient || emitted || attempt < 1 || attempt >= MaxAttempts {
		return 0, false
	}
	return (100 * time.Millisecond) << (attempt - 1), true
}
