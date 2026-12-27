package tui

import (
	"context"

	rpc "github.com/jiawei666/egent/entry/client"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// Client 是 TUI 使用的最小内核操作集合，全部收发协议生成的消息。
type Client interface {
	// CreateSession 创建会话并返回持久化后的会话。
	CreateSession(
		ctx context.Context,
		request *egentv2.CreateSessionRequest,
	) (*egentv2.Session, error)
	// SubscribeSession 订阅会话在创建之后发布的轮次事件。
	SubscribeSession(
		ctx context.Context,
		sessionID string,
	) (rpc.EventStream, error)
	// ListSessionEntries 返回最近更新的历史会话及其轮次状态。
	ListSessionEntries(
		ctx context.Context,
		limit int,
	) ([]*egentv2.SessionSummary, error)
	// SessionTree 返回会话所在根会话与未关闭的子代理会话。
	SessionTree(ctx context.Context, sessionID string) ([]*egentv2.SessionSummary, error)
	// CloseSession 关闭一个会话，关闭后它不再出现在会话列表里。
	CloseSession(ctx context.Context, sessionID string) error
	// HoldSession 尝试持有会话，不接管其他客户端的持有权。
	HoldSession(ctx context.Context, sessionID string) error
	// TakeoverSession 按用户明确要求接管会话。
	TakeoverSession(ctx context.Context, sessionID string) error
	// SessionOccupancy 返回当前客户端看到的会话占用。
	SessionOccupancy(ctx context.Context, sessionID string) (egentv2.Occupancy, error)
	// LoadSession 返回会话快照与全部原始消息。
	LoadSession(
		ctx context.Context,
		sessionID string,
	) (*egentv2.SessionSnapshot, []*egentv2.Message, error)
	// StartTurn 启动一个 Agent 轮次。
	StartTurn(
		ctx context.Context,
		request *egentv2.StartTurnRequest,
	) (*egentv2.Turn, error)
	// Turn 返回一条轮次记录。
	Turn(ctx context.Context, turnID string) (*egentv2.GetTurnResponse, error)
	// WaitTurn 等待轮次到达终态并返回记录。
	WaitTurn(ctx context.Context, turnID string) (*egentv2.WaitTurnResponse, error)
	// ModelContext 返回会话可见历史的估算与最近检查点。
	ModelContext(ctx context.Context, sessionID string) (*egentv2.GetModelContextResponse, error)
	// InjectInput 向运行中的轮次注入输入。
	InjectInput(ctx context.Context, request *egentv2.InjectInputRequest) error
	// CancelTurn 取消运行中的轮次。
	CancelTurn(ctx context.Context, turnID string) error
	// Goal 返回会话当前的持久目标；没有目标时返回 nil。
	Goal(ctx context.Context, sessionID string) (*egentv2.Goal, error)
	// Todos 返回会话当前的本轮清单；没有清单时返回空列表。
	Todos(ctx context.Context, sessionID string) ([]*egentv2.TodoItem, error)
	// PauseGoal 停止会话的自动续行。
	PauseGoal(ctx context.Context, sessionID string) (*egentv2.Goal, error)
	// ResumeGoal 重新开始自动续行。
	ResumeGoal(ctx context.Context, sessionID string) (*egentv2.Goal, error)
	// ClearGoal 删除会话的目标。
	ClearGoal(ctx context.Context, sessionID string) error
	// CreateGoal 为会话建立目标；内核在会话空闲时立即开始第一轮。
	CreateGoal(ctx context.Context, sessionID string, objective string) (*egentv2.CreateGoalResponse, error)
	// UpdateGoalObjective 替换已有目标的完成标准，其余状态保持不变。
	UpdateGoalObjective(ctx context.Context, sessionID string, objective string) (*egentv2.Goal, error)
	// CompactSession 主动压缩会话的模型可见历史。
	CompactSession(ctx context.Context, sessionID string) (*egentv2.Compaction, error)
	// ListSkills 返回工作目录下可用的技能目录。
	ListSkills(ctx context.Context, workingDirectory string) ([]*egentv2.SkillInfo, error)
}

// Options 描述启动 TUI 所需的展示和会话参数。
type Options struct {
	// ModelName 是状态栏展示的模型名称。
	ModelName string
	// ModelSwitcher 提供服务商模型列表和切换能力，为空时不支持 /model。
	ModelSwitcher rpc.ModelSwitcher
	// ContextWindow 是底部栏展示上下文占用时使用的模型窗口 token 上限。
	ContextWindow int
	// WorkingDirectory 是启动 TUI 时的工作目录。
	WorkingDirectory string
	// GitBranch 是底部信息行展示的当前分支，为空时启动时自动检测。
	GitBranch string
	// LogPath 是进程日志文件路径。
	LogPath string
	// MCPLoading 表示 MCP 服务器仍在后台连接，加载完成前不允许创建会话或启动轮次。
	MCPLoading bool
	// MCPReady 在后台 MCP 加载结束时投递一次结果。
	//
	// 为空表示没有需要等待的 MCP 加载。
	MCPReady <-chan rpc.MCPLoadResult
}
