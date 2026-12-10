package domain

import (
	"context"
	"time"
)

// GoalStatus 是 goal 的生命周期状态。
type GoalStatus string

const (
	// GoalActive 表示目标进行中，允许自动续行。
	GoalActive GoalStatus = "active"
	// GoalPaused 表示目标被暂停，自动续行停止但状态保留。
	GoalPaused GoalStatus = "paused"
	// GoalBlocked 表示目标因具体阻塞条件停止，等待人处理。
	GoalBlocked GoalStatus = "blocked"
	// GoalCompleted 表示目标已经达成。
	GoalCompleted GoalStatus = "completed"
)

// DefaultGoalMaxTurns 是新建目标默认允许的续行轮数。
//
// 上限按轮次而不是步数计量：单轮的失控由 Agent 的步数硬停兜住，这里只约束
// 跨轮总量，避免一个目标无人值守地跑一整天。
const DefaultGoalMaxTurns = 64

// StepStatus 是清单条目的完成状态。
type StepStatus string

const (
	// StepPending 表示步骤尚未开始。
	StepPending StepStatus = "pending"
	// StepInProgress 表示步骤正在进行。
	//
	// 取值沿用模型熟悉的 in_progress：清单状态由模型填，用 doing 这种自造词会
	// 被写成 in_progress 再被拒一次。
	StepInProgress StepStatus = "in_progress"
	// StepDone 表示步骤已经完成。
	StepDone StepStatus = "done"
)

// Goal 是一个跨轮次持续存在的完成目标。
//
// 一个会话最多保留一个 goal。Revision 在每次成功变更后递增，调用方的变更
// 必须携带读到的 Revision，用来拒绝基于陈旧视图的覆盖。
//
// 目标只描述"要达成什么"：计划与进度不在目标里，而在会话清单
// （SessionTodos）和工作区现状里。
type Goal struct {
	// SessionID 是 goal 所属会话的标识。
	SessionID string
	// Objective 是完成标准，续行时逐字注入模型上下文。
	Objective string
	// Status 是当前生命周期状态。
	Status GoalStatus
	// TurnsStarted 是已经开始的续行轮数。
	TurnsStarted int
	// MaxTurns 是允许的最大续行轮数。
	MaxTurns int
	// BlockedReason 是阻塞原因，仅在 Status 为 GoalBlocked 时非空。
	BlockedReason string
	// Revision 是乐观并发版本，从 1 开始。
	Revision int64
	// CreatedAt 是 goal 创建时间。
	CreatedAt time.Time
	// UpdatedAt 是 goal 最后变更时间。
	UpdatedAt time.Time
}

// GoalRepository 持久化每个会话最多一个 goal。
//
// 变更采用乐观并发：Update 只在传入的 Revision 与当前记录一致时成功，
// 成功后返回 Revision 已递增的新记录。
type GoalRepository interface {
	// Get 读取会话的 goal；没有时返回 nil 且不报错。
	Get(ctx context.Context, sessionID string) (*Goal, error)
	// Create 创建新 goal；会话已有 goal 时返回可识别的冲突错误。
	Create(ctx context.Context, goal Goal) error
	// Update 以 goal.Revision 为条件替换记录，返回递增版本后的新记录。
	Update(ctx context.Context, goal Goal) (Goal, error)
	// Delete 删除会话的 goal；记录不存在时保持原状。
	Delete(ctx context.Context, sessionID string) error
	// BeginTurn 原子地为一个 active 且未达上限的 goal 预留下一轮，
	// 返回轮次已递增的新记录；失败时返回可识别的冲突或上限错误。
	BeginTurn(ctx context.Context, sessionID string, at time.Time) (Goal, error)
}
