package domain

import (
	"context"
	"time"
)

// SessionRepository 持久化会话生命周期事实。
type SessionRepository interface {
	// Create 创建一条新会话记录。
	Create(ctx context.Context, session *Session) error
	// Get 按标识读取会话；不存在时应返回可识别的未找到错误。
	Get(ctx context.Context, sessionID string) (*Session, error)
	// List 按最近更新时间倒序返回会话；limit 小于等于零时返回全部。
	List(ctx context.Context, limit int) ([]Session, error)
	// ListChildren 按创建时间升序返回指定父会话下尚未关闭的子会话。
	ListChildren(ctx context.Context, parentSessionID string) ([]Session, error)
	// Close 把会话标记为关闭；已经关闭的会话保留历史但不再参与子代理列表。
	Close(ctx context.Context, sessionID string, closedAt time.Time) error
	// NextTurnSequence 为会话分配下一个单调递增的轮次序号。
	NextTurnSequence(ctx context.Context, sessionID string) (uint64, error)
	// SaveContextAnchor 保存会话最近一次真实请求的用量锚；零值表示清除锚。
	SaveContextAnchor(ctx context.Context, sessionID string, anchor ContextAnchor) error
}

// MessageRepository 持久化只追加的会话消息。
//
// Append 返回补全持久化 ID 和序号后的消息。
type MessageRepository interface {
	// Append 原子地追加一组消息并分配持久化标识和序号；
	// 返回消息与入参一一对应，并保持相同顺序。
	Append(ctx context.Context, messages []Message) ([]Message, error)
	// List 按序号顺序返回指定会话的全部原始消息。
	List(ctx context.Context, sessionID string) ([]Message, error)
}

// CompactionRepository 持久化上下文压缩检查点。
//
// Append 记录检查点及其来源范围，但不得删除或改写原始消息。
type CompactionRepository interface {
	// Append 保存一次压缩检查点。
	Append(ctx context.Context, compaction ContextCompaction) error
	// List 按创建顺序返回指定会话的压缩检查点。
	List(ctx context.Context, sessionID string) ([]ContextCompaction, error)
}

// SessionLeaseRepository 持久化跨进程的会话轮次占用。
//
// 占用以会话为单位（一个会话最多一行），只允许一个进程持有；心跳停止超过
// 阈值后视为过期，其他进程可以接管，避免进程崩溃后会话永久不可用。
// 同一进程内的并发轮次由 Runtime 内存保证串行，因此这里只按会话和持有者
// 记账，不需要轮次级的栅栏标记。
type SessionLeaseRepository interface {
	// Acquire 取得会话占用；空闲、已过期或已由同一 owner 持有时成功，
	// 仍被其他 owner 持有时返回可识别的占用冲突错误。
	Acquire(ctx context.Context, lease SessionLease, staleBefore time.Time) error
	// Heartbeat 刷新占用心跳；占用已被其他进程接管时返回未找到错误，
	// 调用方不需要再重试。
	Heartbeat(ctx context.Context, sessionID string, owner string, at time.Time) error
	// Release 释放该持有者的占用；占用不存在或已易主时保持原状，
	// 避免迟到的释放拆掉别人的锁。
	Release(ctx context.Context, sessionID string, owner string) error
	// Get 读取会话占用；没有记录时返回可识别的未找到错误。
	Get(ctx context.Context, sessionID string) (*SessionLease, error)
}
