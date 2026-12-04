package apperrors

import "errors"

// ErrStorageNotFound 表示请求的持久化记录不存在。
var ErrStorageNotFound = errors.New("storage: record not found")

// ErrStorageLeaseBusy 表示会话占用仍由其他持有者维持，尚未过期。
var ErrStorageLeaseBusy = errors.New("storage: session lease is busy")
