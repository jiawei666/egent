package apperrors

import "errors"

// ErrStorageNotFound 表示请求的持久化记录不存在。
var ErrStorageNotFound = errors.New("storage: record not found")

// ErrStorageGoalExists 表示会话已经有 goal，不能再创建。
var ErrStorageGoalExists = errors.New("storage: goal already exists")

// ErrStorageGoalStale 表示变更携带的 goal 版本已经过期。
var ErrStorageGoalStale = errors.New("storage: goal revision is stale")

// ErrStorageGoalTurnLimit 表示 goal 已经用完全部续行轮次。
var ErrStorageGoalTurnLimit = errors.New("storage: goal turn limit reached")

// ErrStorageRequestConflict 表示同一个请求凭据被用于内容不同的接受请求。
var ErrStorageRequestConflict = errors.New("storage: request id reused with different content")
