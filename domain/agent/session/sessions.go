package session

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// Sessions 是会话聚合对应用层暴露的领域方法。
//
// 每个方法自己完成「加载会话 → 应用聚合规则 → 落库」，应用层只决定何时调用。
// 仓储端口由 NewSessions 注入；没有注入时用例只有内存状态，需要落库的方法报错。
type Sessions struct {
	// store 是会话聚合的持久化端口。
	store SessionStore
}

// NewSessions 用会话仓储端口构造会话领域方法。
func NewSessions(store SessionStore) *Sessions {
	return &Sessions{store: store}
}

// Persistent 报告是否接入了仓储；未接入时用例只保留内存状态。
func (s *Sessions) Persistent() bool {
	return s != nil && s.store != nil
}

// Load 按标识读取会话。
func (s *Sessions) Load(ctx context.Context, sessionID string) (*Session, error) {
	if !s.Persistent() {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.store.Get(ctx, sessionID)
}

// List 按最近更新时间倒序返回会话；limit 小于等于零时返回全部。
func (s *Sessions) List(ctx context.Context, limit int) ([]Session, error) {
	if !s.Persistent() {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.store.List(ctx, limit)
}

// ListChildren 按创建时间升序返回指定父会话下尚未关闭的子会话。
func (s *Sessions) ListChildren(ctx context.Context, parentSessionID string) ([]Session, error) {
	if !s.Persistent() {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.store.ListChildren(ctx, parentSessionID)
}

// Create 把新会话交给仓储；标识唯一由仓储保证。
func (s *Sessions) Create(ctx context.Context, session *Session) error {
	if !s.Persistent() {
		return fmt.Errorf("runtime: session repository is not configured")
	}
	if session == nil {
		return fmt.Errorf("runtime: session is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.store.Create(ctx, session)
}

// Close 关闭会话：按聚合规则定下首次关闭时间，再落库。
func (s *Sessions) Close(ctx context.Context, sessionID string, at time.Time) error {
	session, err := s.Load(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}
	if session == nil {
		return fmt.Errorf("runtime: load session %s: %w", sessionID, apperrors.ErrStorageNotFound)
	}
	session.Close(at)
	if err := s.store.Close(ctx, sessionID, session.ClosedAt); err != nil {
		return fmt.Errorf("runtime: close session: %w", err)
	}
	return nil
}

// SaveContextAnchor 保存会话最近一次真实请求的用量锚；零值表示清除锚。
func (s *Sessions) SaveContextAnchor(
	ctx context.Context,
	sessionID string,
	anchor modelcontext.ContextAnchor,
) error {
	if !s.Persistent() {
		return fmt.Errorf("runtime: session repository is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.store.SaveContextAnchor(ctx, sessionID, anchor)
}

// NextTurnSequence 为会话分配下一个单调递增的轮次序号。
func (s *Sessions) NextTurnSequence(ctx context.Context, sessionID string) (uint64, error) {
	if !s.Persistent() {
		return 0, fmt.Errorf("runtime: session repository is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return 0, fmt.Errorf("runtime: session id is required")
	}
	return s.store.NextTurnSequence(ctx, sessionID)
}
