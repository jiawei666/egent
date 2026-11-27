package apperrors

import "errors"

// ErrStorageNotFound 表示请求的持久化记录不存在。
var ErrStorageNotFound = errors.New("storage: record not found")
