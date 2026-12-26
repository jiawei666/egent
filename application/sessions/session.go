package sessions

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jiawei666/egent/application/runtime"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convhistory "github.com/jiawei666/egent/domain/conversation/history"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// Sessions 维护会话生命周期、模型可见历史和 Agent 绑定。
type Sessions struct {
	state *runtime.State
	// sessionDomain 是会话聚合的领域方法，负责会话事实的读写。
	sessionDomain *agentsession.Sessions
	// messages 是消息日志的领域方法，历史追加与读取都经它。
	messages *convhistory.Messages
	// checkpoints 是压缩检查点的领域方法。
	checkpoints *modelcontext.Checkpoints
}

// New 构造会话用例，共享内核状态与三类仓储端口。
func New(
	state *runtime.State,
	sessions agentsession.SessionStore,
	messages convhistory.MessageStore,
	checkpoints modelcontext.CheckpointStore,
) *Sessions {
	return &Sessions{
		state:         state,
		sessionDomain: agentsession.NewSessions(sessions),
		messages:      convhistory.NewMessages(messages),
		checkpoints:   modelcontext.NewCheckpoints(checkpoints),
	}
}

// loadSession 优先返回内存缓存，未命中时从仓储加载可见消息。
func (m *Sessions) loadSession(
	ctx context.Context,
	sessionID string,
) (*runtime.Session, error) {
	m.state.Mu.RLock()
	session := m.state.Sessions[sessionID]
	m.state.Mu.RUnlock()
	if session != nil {
		return session, nil
	}

	messages, err := m.loadVisibleMessages(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}

	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	if existing := m.state.Sessions[sessionID]; existing != nil {
		return existing, nil
	}
	session = &runtime.Session{Messages: runtime.CloneMessages(messages)}
	m.state.Sessions[sessionID] = session
	return session, nil
}

// Reload 从仓储重新加载可见消息并刷新内存缓存。
func (m *Sessions) Reload(
	ctx context.Context,
	sessionID string,
) (*runtime.Session, error) {
	if !m.messages.Persistent() && !m.checkpoints.Persistent() {
		return m.loadSession(ctx, sessionID)
	}
	messages, err := m.loadVisibleMessages(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: reload session %s: %w", sessionID, err)
	}

	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	session := m.state.EnsureSession(sessionID)
	session.Messages = runtime.CloneMessages(messages)
	return session, nil
}

// ContextAnchor 读取会话最近一次真实请求的用量锚。
//
// 锚只影响估算精度，读不到时退回零值即可，不阻塞轮次启动。
func (m *Sessions) ContextAnchor(
	ctx context.Context,
	sessionID string,
) modelcontext.ContextAnchor {
	if !m.sessionDomain.Persistent() {
		return modelcontext.ContextAnchor{}
	}
	session, err := m.sessionDomain.Load(ctx, sessionID)
	if err != nil {
		slog.Debug(
			"context anchor unavailable",
			"session_id", sessionID,
			"error", err,
		)
		return modelcontext.ContextAnchor{}
	}
	return session.ContextAnchor
}

// loadVisibleMessages 读取原始消息和压缩检查点，并派生模型可见消息面。
func (m *Sessions) loadVisibleMessages(
	ctx context.Context,
	sessionID string,
) ([]convmessage.Message, error) {
	if !m.messages.Persistent() {
		return nil, nil
	}
	messages, err := m.messages.List(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	if !m.checkpoints.Persistent() {
		return messages, nil
	}
	compactions, err := m.checkpoints.List(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list compactions: %w", err)
	}
	return convhistory.VisibleMessages(messages, compactions), nil
}

// SessionMessagesWith 记录本轮新增输入，并返回 Agent 本轮应接收的完整模型可见
// 会话，以及已经持久化的新增输入。
func (m *Sessions) SessionMessagesWith(
	ctx context.Context,
	sessionID string,
	turnID string,
	turnSequence uint64,
	messages []convmessage.Message,
) ([]convmessage.Message, []convmessage.Message, error) {
	if _, err := m.Reload(ctx, sessionID); err != nil {
		return nil, nil, err
	}
	incoming := NormalizeMessages(
		sessionID,
		turnID,
		turnSequence,
		messages,
	)
	if m.messages.Persistent() {
		persisted, err := m.messages.Append(ctx, incoming)
		if err != nil {
			return nil, nil, fmt.Errorf("runtime: append input messages: %w", err)
		}
		incoming = persisted
	}

	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	session := m.state.EnsureSession(sessionID)
	session.Messages = append(session.Messages, incoming...)
	return runtime.CloneMessages(session.Messages), runtime.CloneMessages(incoming), nil
}

// MergeAcceptedInputs 把接受事务写入的输入并入内存缓存，并返回模型可见历史。
//
// 仓储模式下的可见历史由重载带入（提交已经落库）；只有内存模式才需要手工追加。
func (m *Sessions) MergeAcceptedInputs(
	ctx context.Context,
	sessionID string,
	turnSequence uint64,
	inputs []convmessage.Message,
) ([]convmessage.Message, error) {
	if _, err := m.Reload(ctx, sessionID); err != nil {
		return nil, err
	}
	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	session := m.state.EnsureSession(sessionID)
	session.TurnCount = turnSequence
	if !m.messages.Persistent() {
		session.Messages = append(session.Messages, runtime.CloneMessages(NormalizeMessages(sessionID, "", turnSequence, inputs))...)
	}
	return runtime.CloneMessages(session.Messages), nil
}

// SessionMessages 返回会话当前模型可见消息的副本。
func (m *Sessions) SessionMessages(
	ctx context.Context,
	sessionID string,
) ([]convmessage.Message, error) {
	session, err := m.Reload(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	m.state.Mu.RLock()
	defer m.state.Mu.RUnlock()
	return runtime.CloneMessages(session.Messages), nil
}

// AppendTurnMessages 只更新内存缓存；下一步收件箱消息的持久化由 Agent 负责。
func (m *Sessions) AppendTurnMessages(
	sessionID string,
	turnID string,
	turnSequence uint64,
	messages []convmessage.Message,
) {
	if len(messages) == 0 {
		return
	}
	incoming := NormalizeMessages(
		sessionID,
		turnID,
		turnSequence,
		messages,
	)
	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	session := m.state.EnsureSession(sessionID)
	session.Messages = append(session.Messages, incoming...)
}

// RecordTurnResult 只更新内存缓存；所有模型和工具消息（包括最终助手消息）的
// 持久化由 Agent 负责。
func (m *Sessions) RecordTurnResult(
	sessionID string,
	turnID string,
	turnSequence uint64,
	result convmessage.Message,
) {
	result = normalizeSessionMessage(
		sessionID,
		turnID,
		turnSequence,
		result,
	)

	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	session := m.state.EnsureSession(sessionID)
	session.Messages = append(session.Messages, result)
}

// normalizeSessionMessages 逐条补齐消息的会话、轮次和标识信息。
// NormalizeMessages 逐条补齐消息的会话、轮次和标识信息。
func NormalizeMessages(
	sessionID string,
	turnID string,
	turnSequence uint64,
	messages []convmessage.Message,
) []convmessage.Message {
	normalized := make([]convmessage.Message, 0, len(messages))
	for _, message := range messages {
		normalized = append(
			normalized,
			normalizeSessionMessage(sessionID, turnID, turnSequence, message),
		)
	}
	return normalized
}

// normalizeSessionMessage 补齐单条消息的会话归属、轮次、来源和时间。
func normalizeSessionMessage(
	sessionID string,
	turnID string,
	turnSequence uint64,
	message convmessage.Message,
) convmessage.Message {
	message.SessionID = sessionID
	if turnID != "" {
		message.TurnID = turnID
	}
	if turnSequence > 0 {
		message.TurnSequence = turnSequence
	}
	if message.ID == "" {
		message.ID = runtime.NextID("message")
	}
	if message.Source.Kind == "" && message.Role == convmessage.RoleUser {
		message.Source.Kind = convmessage.MessageSourceUser
	}
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now()
	}
	message.Parts = append([]convmessage.ContentPart(nil), message.Parts...)
	return message
}

// CreateSessionRequest 请求内核在开始轮次前创建会话。
type CreateSessionRequest struct {
	// ID 是调用方指定的会话标识；为空时由内核生成。
	ID string
	// Title 是面向用户的会话标题。
	Title string
	// WorkingDir 是创建会话时的工作目录快照，用于侧边栏按项目分组。
	WorkingDir string
	// ParentSessionID 是子 Agent 会话的父会话标识；普通会话留空。
	ParentSessionID string
	// AgentType 是会话绑定且必须提供的 Agent 类型。
	AgentType agentsession.AgentType
	// InitialInstruction 是会话固定的基础系统指令。
	InitialInstruction string
}

// CreateSession 创建一个新会话；持久化模式下由仓储保证标识唯一。
func (m *Sessions) CreateSession(
	ctx context.Context,
	request CreateSessionRequest,
) (agentsession.Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// 加载结束前注册表仍在写入，不能读取工具快照或留下空会话。
	if m.state.ToolsLoading() {
		return agentsession.Session{}, apperrors.ErrRuntimeToolsLoading
	}
	sessionID := strings.TrimSpace(request.ID)
	if sessionID == "" {
		sessionID = newSessionID()
	}
	agentType := agentsession.AgentType(strings.TrimSpace(string(request.AgentType)))
	if agentType == "" {
		return agentsession.Session{}, fmt.Errorf("runtime: agent type is required")
	}
	registration, err := m.AgentRegistration(agentType)
	if err != nil {
		return agentsession.Session{}, err
	}
	var toolRefs []agentsession.ToolRef
	if registration.Tools != nil {
		toolRefs = registration.Tools.Refs()
	}

	now := time.Now()
	session := agentsession.Session{
		ID:                 sessionID,
		Title:              request.Title,
		WorkingDir:         strings.TrimSpace(request.WorkingDir),
		ParentSessionID:    request.ParentSessionID,
		AgentType:          agentType,
		ToolRefs:           toolRefs,
		InitialInstruction: request.InitialInstruction,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if m.sessionDomain.Persistent() {
		if err := m.sessionDomain.Create(ctx, &session); err != nil {
			return agentsession.Session{}, fmt.Errorf("runtime: create session: %w", err)
		}
	}

	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	if !m.sessionDomain.Persistent() {
		if _, exists := m.state.Sessions[sessionID]; exists {
			return agentsession.Session{}, fmt.Errorf("runtime: session %s already exists", sessionID)
		}
	}
	m.state.Sessions[sessionID] = &runtime.Session{
		AgentType: agentType,
		ToolRefs:  cloneToolRefs(toolRefs),
	}
	return session, nil
}

// HoldSession 检查会话是否存在且开放。客户端持有权由协议层管理。
func (m *Sessions) HoldSession(ctx context.Context, sessionID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("runtime: session id is required")
	}
	if !m.sessionDomain.Persistent() {
		m.state.Mu.RLock()
		session := m.state.Sessions[sessionID]
		m.state.Mu.RUnlock()
		if session == nil {
			return fmt.Errorf("%w: session %s", apperrors.ErrStorageNotFound, sessionID)
		}
		return nil
	}
	session, err := m.sessionDomain.Load(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}
	if !session.IsOpen() {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeSessionClosed, sessionID)
	}
	return nil
}

// SessionOccupancy 校验会话，运行时不记录客户端占用。
func (m *Sessions) SessionOccupancy(ctx context.Context, sessionID string) (agentsession.SessionOccupancy, error) {
	return agentsession.SessionOccupancy{}, m.HoldSession(ctx, sessionID)
}

// ListSessionEntries 按最近更新时间倒序返回可切换的持久化会话及其轮次状态。
func (m *Sessions) ListSessionEntries(
	ctx context.Context,
	limit int,
) ([]agentturn.SessionEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !m.sessionDomain.Persistent() {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}
	sessions, err := m.sessionDomain.List(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("runtime: list sessions: %w", err)
	}
	entries := make([]agentturn.SessionEntry, 0, len(sessions))
	for _, session := range sessions {
		// 已关闭的会话只保留历史，不再出现在可切换列表里。
		if !session.IsOpen() {
			continue
		}
		entries = append(entries, m.sessionEntry(session))
	}
	return entries, nil
}

// CloseSession 先持久化关闭时间，再取消本进程仍在运行的轮次。
// 写入失败时保留运行状态，已接受轮次的收尾仍可写入历史。
func (m *Sessions) CloseSession(ctx context.Context, sessionID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("runtime: session id is required")
	}
	if !m.sessionDomain.Persistent() {
		return fmt.Errorf("runtime: session repository is not configured")
	}
	// 与启动共用名额，避免漏掉已接受但尚未登记句柄的轮次。
	// 关闭允许已有运行轮次，仓储操作和取消均在锁外执行。
	m.state.Mu.Lock()
	if _, busy := m.state.SessionStarts[sessionID]; busy {
		m.state.Mu.Unlock()
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeSessionBusy, sessionID)
	}
	m.state.SessionStarts[sessionID] = struct{}{}
	m.state.Mu.Unlock()
	defer m.state.ReleaseSessionTurnReservation(sessionID)

	// 关闭时间由领域方法按聚合规则定下来再落库，应用层只负责名额与取消。
	if err := m.sessionDomain.Close(ctx, sessionID, time.Now()); err != nil {
		return err
	}
	m.state.CancelSessionTurns(sessionID)
	return nil
}

// LoadSession 返回持久化会话及其全部原始消息，用于重绘历史界面。
func (m *Sessions) LoadSession(
	ctx context.Context,
	sessionID string,
) (agentsession.SessionSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return agentsession.SessionSnapshot{}, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return agentsession.SessionSnapshot{}, fmt.Errorf("runtime: session id is required")
	}
	if !m.sessionDomain.Persistent() {
		return agentsession.SessionSnapshot{}, fmt.Errorf(
			"runtime: session repository is not configured",
		)
	}

	session, err := m.sessionDomain.Load(ctx, sessionID)
	if err != nil {
		return agentsession.SessionSnapshot{}, fmt.Errorf(
			"runtime: load session %s: %w",
			sessionID,
			err,
		)
	}
	var messages []convmessage.Message
	if m.messages.Persistent() {
		messages, err = m.messages.List(ctx, sessionID)
		if err != nil {
			return agentsession.SessionSnapshot{}, fmt.Errorf(
				"runtime: list session messages %s: %w",
				sessionID,
				err,
			)
		}
	}
	return agentsession.SessionSnapshot{
		Session:  *session,
		Messages: runtime.CloneMessages(messages),
	}, nil
}

// RequireSession 确认会话存在，并同步持久化仓储中的轮次计数。
func (m *Sessions) RequireSession(ctx context.Context, sessionID string) error {
	if !m.sessionDomain.Persistent() {
		return nil
	}
	session, err := m.sessionDomain.Load(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}
	m.state.Mu.Lock()
	cached := m.state.EnsureSession(sessionID)
	cached.TurnCount = session.TurnCount
	cached.AgentType = session.AgentType
	cached.ToolRefs = cloneToolRefs(session.ToolRefs)
	cached.WorkingDir = session.WorkingDir
	m.state.Mu.Unlock()
	return nil
}

// WorkingDirectory 返回会话记录的工作目录；没有记录时返回空并回退默认目录。
func (m *Sessions) WorkingDirectory(sessionID string) string {
	m.state.Mu.RLock()
	defer m.state.Mu.RUnlock()
	session, exists := m.state.Sessions[sessionID]
	if !exists {
		return ""
	}
	return session.WorkingDir
}

// AllocateTurnSequence 为会话分配下一个单调递增的轮次序号。
func (m *Sessions) AllocateTurnSequence(
	ctx context.Context,
	sessionID string,
) (uint64, error) {
	if m.sessionDomain.Persistent() {
		sequence, err := m.sessionDomain.NextTurnSequence(ctx, sessionID)
		if err != nil {
			return 0, fmt.Errorf("runtime: allocate turn sequence: %w", err)
		}
		m.state.Mu.Lock()
		m.state.EnsureSession(sessionID).TurnCount = sequence
		m.state.Mu.Unlock()
		return sequence, nil
	}

	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	session := m.state.EnsureSession(sessionID)
	session.TurnCount++
	return session.TurnCount, nil
}

// newSessionID 生成新的会话标识。
func newSessionID() string {
	return runtime.NextID("session")
}

// Persistent 报告会话是否接入了持久化仓储。
func (m *Sessions) Persistent() bool {
	return m.sessionDomain.Persistent()
}

// LoadRecord 读取会话聚合事实。
func (m *Sessions) LoadRecord(ctx context.Context, sessionID string) (agentsession.Session, error) {
	session, err := m.sessionDomain.Load(ctx, sessionID)
	if err != nil {
		return agentsession.Session{}, err
	}
	if session == nil {
		return agentsession.Session{}, apperrors.ErrStorageNotFound
	}
	return *session, nil
}

// ListChildren 返回指定父会话下尚未关闭的子会话。
func (m *Sessions) ListChildren(ctx context.Context, parentSessionID string) ([]agentsession.Session, error) {
	return m.sessionDomain.ListChildren(ctx, parentSessionID)
}

// CloseRecord 关闭会话：按会话聚合规则定下首次关闭时间并落库。
func (m *Sessions) CloseRecord(ctx context.Context, sessionID string, at time.Time) error {
	return m.sessionDomain.Close(ctx, sessionID, at)
}

// SaveContextAnchor 保存会话最近一次真实请求的用量锚；没有持久化仓储时不做事。
func (m *Sessions) SaveContextAnchor(
	ctx context.Context,
	sessionID string,
	anchor modelcontext.ContextAnchor,
) error {
	if !m.sessionDomain.Persistent() {
		return nil
	}
	return m.sessionDomain.SaveContextAnchor(ctx, sessionID, anchor)
}

// ListMessages 按序号返回会话的原始消息。
func (m *Sessions) ListMessages(ctx context.Context, sessionID string) ([]convmessage.Message, error) {
	return m.messages.List(ctx, sessionID)
}

// ListCheckpoints 按创建顺序返回会话的压缩检查点。
func (m *Sessions) ListCheckpoints(
	ctx context.Context,
	sessionID string,
) ([]modelcontext.ContextCompaction, error) {
	return m.checkpoints.List(ctx, sessionID)
}

// TurnCount 返回会话已经分配的轮次数量。
func (m *Sessions) TurnCount(ctx context.Context, sessionID string) (uint64, error) {
	if m.sessionDomain.Persistent() {
		session, err := m.sessionDomain.Load(ctx, sessionID)
		if err != nil {
			return 0, fmt.Errorf("runtime: load session %s: %w", sessionID, err)
		}
		return session.TurnCount, nil
	}
	m.state.Mu.RLock()
	defer m.state.Mu.RUnlock()
	session := m.state.Sessions[sessionID]
	if session == nil {
		return 0, nil
	}
	return session.TurnCount, nil
}
