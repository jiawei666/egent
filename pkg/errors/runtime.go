package apperrors

import "errors"

var (
	// ErrRuntimeAgentNotFound 表示 Runtime 中不存在指定名称的 Agent。
	ErrRuntimeAgentNotFound = errors.New("runtime: agent not found")
	// ErrRuntimeAgentAlreadyRegistered 表示 Agent 名称已经被注册。
	ErrRuntimeAgentAlreadyRegistered = errors.New("runtime: agent already registered")
	// ErrRuntimeTurnNotFound 表示 Runtime 中不存在指定轮次。
	ErrRuntimeTurnNotFound = errors.New("runtime: turn not found")
	// ErrRuntimeTurnNotRunning 表示轮次已经结束或当前不可接收输入。
	ErrRuntimeTurnNotRunning = errors.New("runtime: turn is not running")
	// ErrRuntimeSubagentUnauthorized 表示调用方无权操作指定子 Agent。
	ErrRuntimeSubagentUnauthorized = errors.New("runtime: subagent is not owned by the caller")
	// ErrRuntimeSubscriberLagged 表示事件订阅者积压并超过缓冲上限。
	ErrRuntimeSubscriberLagged = errors.New("runtime: event subscriber lagged")
	// ErrRuntimeNotImplemented 表示 Runtime 功能尚未实现。
	ErrRuntimeNotImplemented = errors.New("runtime: not implemented")
)
