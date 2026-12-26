package session

import (
	"context"
	"time"

	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// SessionStore 是会话聚合的持久化端口。
//
// 接口由领域定义，基础设施实现，装配时注入领域方法。领域不导入具体存储。
type SessionStore interface {
	// Create 创建一条新会话记录。
	Create(ctx context.Context, session *Session) error
	// Get 按标识读取会话；不存在时返回可识别的未找到错误。
	Get(ctx context.Context, sessionID string) (*Session, error)
	// List 按最近更新时间倒序返回会话；limit 小于等于零时返回全部。
	List(ctx context.Context, limit int) ([]Session, error)
	// ListChildren 按创建时间升序返回指定父会话下尚未关闭的子会话。
	ListChildren(ctx context.Context, parentSessionID string) ([]Session, error)
	// Close 记录会话的关闭时间；已经关闭的会话保留历史。
	Close(ctx context.Context, sessionID string, closedAt time.Time) error
	// NextTurnSequence 为会话分配下一个单调递增的轮次序号。
	NextTurnSequence(ctx context.Context, sessionID string) (uint64, error)
	// SaveContextAnchor 保存最近一次真实请求的用量锚；零值表示清除锚。
	SaveContextAnchor(ctx context.Context, sessionID string, anchor modelcontext.ContextAnchor) error
}

// GoalStore 是会话目标的持久化端口。
//
// 变更采用乐观并发：Update 只在传入的 Revision 与当前记录一致时成功，
// 成功后返回 Revision 已递增的新记录。
type GoalStore interface {
	// Get 读取会话的 goal；没有时返回 nil 且不报错。
	Get(ctx context.Context, sessionID string) (*Goal, error)
	// Create 创建新 goal；会话已有 goal 时返回可识别的冲突错误。
	Create(ctx context.Context, goal Goal) error
	// Update 以 goal.Revision 为条件替换记录，返回递增版本后的新记录。
	Update(ctx context.Context, goal Goal) (Goal, error)
	// Delete 删除会话的 goal；记录不存在时保持原状。
	Delete(ctx context.Context, sessionID string) error
	// DeleteIfRevision 只在记录版本仍为 revision 时删除，返回是否真的删掉了。
	//
	// 补偿删除靠它确认「这条记录仍是本次刚写入的那条」：会话与版本在同一条
	// SQL 里比较，期间被接受事务或其他变更动过的记录不会命中。
	DeleteIfRevision(ctx context.Context, sessionID string, revision int64) (bool, error)
}
