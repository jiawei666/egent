package apperrors

import "errors"

// ErrStorageNotFound 表示请求的持久化记录不存在。
var ErrStorageNotFound = errors.New("storage: record not found")

// ErrStorageLeaseBusy 表示会话占用仍由其他持有者维持，尚未过期。
var ErrStorageLeaseBusy = errors.New("storage: session lease is busy")

// ErrStorageGoalExists 表示会话已经有 goal，不能再创建。
var ErrStorageGoalExists = errors.New("storage: goal already exists")

// ErrStorageGoalStale 表示变更携带的 goal 版本已经过期。
var ErrStorageGoalStale = errors.New("storage: goal revision is stale")

// ErrStorageGoalTurnLimit 表示 goal 已经用完全部续行轮次。
var ErrStorageGoalTurnLimit = errors.New("storage: goal turn limit reached")
