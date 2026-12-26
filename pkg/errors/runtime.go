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
	// ErrRuntimeGoalInProgress 表示会话已有的目标仍在推进或暂停，不能被新目标替换。
	ErrRuntimeGoalInProgress = errors.New("runtime: goal is already in progress")

	// ErrRuntimeGoalForbidden 表示这次目标变更的调用方没有资格。
	ErrRuntimeGoalForbidden = errors.New("runtime: goal change is not allowed for this caller")
	// ErrRuntimeSessionClosed 表示会话已经关闭，不再接受新轮次。
	ErrRuntimeSessionClosed = errors.New("runtime: session is closed")
	// ErrRuntimeSessionBusy 表示会话仍有运行中的轮次，不能执行会话级操作。
	ErrRuntimeSessionBusy = errors.New("runtime: session is busy")
	// ErrRuntimeSessionOccupied 表示会话正被其他进程的轮次占用，不能在此启动轮次。
	ErrRuntimeSessionOccupied = errors.New("runtime: session is occupied by another process")
	// ErrRuntimeToolsLoading 表示工具集合仍在后台加载，此刻不接受新轮次。
	ErrRuntimeToolsLoading = errors.New("runtime: tools are still loading")
	// ErrRuntimeSubagentUnauthorized 表示调用方无权操作指定子 Agent。
	ErrRuntimeSubagentUnauthorized = errors.New("runtime: subagent is not owned by the caller")
	// ErrRuntimeSubagentClosed 表示子 Agent 会话已经关闭，不能再收发消息。
	ErrRuntimeSubagentClosed = errors.New("runtime: subagent is closed")
	// ErrRuntimeSubagentDepth 表示子 Agent 试图继续创建子 Agent。
	ErrRuntimeSubagentDepth = errors.New("runtime: subagents cannot create subagents")
	// ErrRuntimeSubscriberLagged 表示事件订阅者积压并超过缓冲上限。
	ErrRuntimeSubscriberLagged = errors.New("runtime: event subscriber lagged")
)

// ErrRuntimeInvalidShutdownTarget 表示关机请求没有指向具体实例。
var ErrRuntimeInvalidShutdownTarget = errors.New("application: invalid shutdown target")
