package turn

import (
	"time"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
)

// SessionEntry 描述会话列表中的一个会话及其最近轮次状态。
//
// 会话列表要把会话元数据和它的活动轮次放在一行展示，这个读模型因此归轮次包：
// 会话自己只认识会话事实，当前轮次的状态由轮次维护。
type SessionEntry struct {
	// agentsession.Session 是会话元数据。
	Session agentsession.Session
	// Status 是会话最近一个轮次的状态；没有轮次时为空。
	Status TurnStatus
	// TurnID 是本进程内该会话运行中轮次的标识；空闲时为空。
	TurnID string
	// StartedAt 是运行中轮次的开始时间；空闲时为零值。
	StartedAt time.Time
}
