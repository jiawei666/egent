// Package contract 是消费层与内核之间的契约：界面、入口和将来的远程客户端
// 都只依赖这里的类型与接口。
//
// 它放在独立包里，是为了让装配层（app）不必认识任何具体界面：装配只负责把
// 内核适配成 Client，谁来实现 Run 由入口决定。
package contract

import (
	"context"
	"github.com/jiawei666/egent/core/runtime"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/skills"
)

// EventStream 是会话事件流。
//
// 这里不用 runtime 的具体订阅类型：那样消费层只能由 runtime 构造出来，
// 测试无法给它一个假实现，网络客户端也没法在包外造出返回值。
type EventStream interface {
	// Events 返回会话事件通道。
	Events() <-chan runtime.SessionEvent
	// Err 返回订阅关闭的原因。
	Err() error
	// Close 结束订阅。
	Close()
}

// Client 是 TUI 使用的最小 Runtime 操作集合。
type Client interface {
	// CreateSession 创建会话并返回持久化后的会话。
	CreateSession(
		ctx context.Context,
		request runtime.CreateSessionRequest,
	) (domain.Session, error)
	// SubscribeSession 订阅会话在创建之后发布的轮次事件。
	SubscribeSession(
		ctx context.Context,
		sessionID string,
	) (EventStream, error)
	// ListSessionEntries 返回最近更新的历史会话及其轮次状态。
	ListSessionEntries(
		ctx context.Context,
		limit int,
	) ([]runtime.SessionEntry, error)
	// CloseSession 关闭一个会话，关闭后它不再出现在会话列表里。
	CloseSession(ctx context.Context, sessionID string) error
	// HoldSession 让本进程持有会话占用；打开或切换过去就算持有，
	// 直到进程退出才释放。
	HoldSession(ctx context.Context, sessionID string) error
	// SessionOccupancy 返回会话是否正被另一个进程的轮次占用。
	SessionOccupancy(
		ctx context.Context,
		sessionID string,
	) (runtime.SessionOccupancy, error)
	// LoadSession 返回历史会话及其原始消息。
	LoadSession(ctx context.Context, sessionID string) (runtime.SessionSnapshot, error)
	// StartTurn 启动一个 Agent 轮次。
	StartTurn(
		ctx context.Context,
		request runtime.StartTurnRequest,
	) (runtime.TurnInfo, error)
	// Interject 向运行中的轮次注入输入。
	Interject(ctx context.Context, request runtime.InterjectRequest) error
	// CancelTurn 取消运行中的轮次。
	CancelTurn(ctx context.Context, turnID string) error
	// Goal 返回会话当前的持久目标；没有目标时返回 nil。
	Goal(ctx context.Context, sessionID string) (*domain.Goal, error)
	// Todos 返回会话当前的本轮清单；没有清单时返回空列表。
	Todos(ctx context.Context, sessionID string) ([]domain.TodoItem, error)
	// PauseGoal 停止会话的自动续行。
	PauseGoal(ctx context.Context, sessionID string) (*domain.Goal, error)
	// ResumeGoal 重新开始自动续行。
	ResumeGoal(ctx context.Context, sessionID string) (*domain.Goal, error)
	// ClearGoal 删除会话的目标。
	ClearGoal(ctx context.Context, sessionID string) error
	// CreateGoal 为会话建立目标；Runtime 在会话空闲时立即开始第一轮。
	CreateGoal(ctx context.Context, sessionID string, objective string) (*domain.Goal, error)
	// UpdateGoalObjective 替换已有目标的完成标准，其余状态保持不变。
	UpdateGoalObjective(ctx context.Context, sessionID string, objective string) (*domain.Goal, error)
	// CompactSession 主动压缩会话的模型可见历史。
	CompactSession(
		ctx context.Context,
		sessionID string,
	) (*domain.ContextCompaction, error)
	// Shutdown 结束本进程的运行：取消运行中的轮次并释放会话占用。
	Shutdown(ctx context.Context) error
}

// Options 描述启动 TUI 所需的展示和会话参数。
type Options struct {
	// AgentType 是新建会话使用的 Agent 类型。
	AgentType domain.AgentType
	// SessionTitle 是新建会话的标题。
	SessionTitle string
	// InitialInstruction 是新建会话的基础系统指令。
	InitialInstruction string
	// ModelName 是状态栏展示的模型名称。
	ModelName string
	// ModelSwitcher 提供服务商模型列表和切换能力，为空时不支持 /model。
	ModelSwitcher ModelSwitcher
	// ContextWindow 是底部栏展示上下文占用时使用的模型窗口 token 上限。
	ContextWindow int
	// WorkingDirectory 是启动 TUI 时的工作目录。
	WorkingDirectory string
	// GitBranch 是底部信息行展示的当前分支，为空时启动时自动检测。
	GitBranch string
	// LogPath 是进程日志文件路径。
	LogPath string
	// SkillsFor 按工作目录返回技能目录，供 / 菜单与技能正文展开使用。
	//
	// 界面不缓存技能清单：新建或切换会话后目录变了，下一次查询自然
	// 拿到新目录下的技能；返回空目录表示没有技能。
	SkillsFor func(workingDirectory string) *skills.Catalog
	// MCPLoading 表示 MCP 服务器仍在后台连接，加载完成前不允许启动轮次。
	MCPLoading bool
	// MCPReady 在后台 MCP 加载结束时投递一次结果。
	//
	// 为空表示没有需要等待的 MCP 加载。
	MCPReady <-chan MCPLoadResult
}

// ModelSwitcher 是应用层提供的模型切换入口。
//
// 列表为空时不支持 /model；切换只影响之后启动的轮次。
type ModelSwitcher interface {
	// Models 返回可切换的模型标识列表。
	Models() []string
	// CurrentModel 返回当前模型标识。
	CurrentModel() string
	// CurrentContextWindow 返回当前模型的上下文窗口 token 上限。
	CurrentContextWindow() int
	// SetModel 切换当前模型并持久化选中记录。
	SetModel(name string) error
}

// MCPLoadResult 描述后台 MCP 加载的最终结果。
type MCPLoadResult struct {
	// ReadyServers 是成功连接的服务器数量。
	ReadyServers int
	// Tools 是暴露给模型的工具数量。
	Tools int
	// Failures 是未连接成功的服务器说明，已格式化为可展示文本。
	Failures []string
	// Err 是整体加载失败的原因，单个服务器失败不放在这里。
	Err error
}
