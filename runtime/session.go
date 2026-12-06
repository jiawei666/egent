package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain"
)

// runtimeSession 是当前模型可见消息面的内存缓存。
type runtimeSession struct {
	// turnCount 是会话最近分配的轮次序号。
	turnCount uint64
	// messages 是当前模型可见且已组装好的会话消息。
	messages []domain.Message
	// agentType 是会话绑定的 Agent 类型。
	agentType domain.AgentType
	// toolRefs 是按顺序保存的函数工具引用。
	toolRefs []domain.ToolRef
	// workingDir 是会话创建时记录的工作目录，供工具解析相对路径。
	workingDir string
}

// SessionSnapshot 是恢复界面历史所需的会话事实和原始消息。
type SessionSnapshot struct {
	// Session 是持久化的会话元数据。
	Session domain.Session
	// Messages 是按持久化序号排列的原始消息，不应用压缩后的可见范围。
	Messages []domain.Message
	// Occupancy 表示会话是否正被其他进程的轮次占用。
	Occupancy SessionOccupancy
}

// loadSession 优先返回内存缓存，未命中时从仓储加载可见消息。
func (m *Manager) loadSession(
	ctx context.Context,
	sessionID string,
) (*runtimeSession, error) {
	m.mu.RLock()
	session := m.sessions[sessionID]
	m.mu.RUnlock()
	if session != nil {
		return session, nil
	}

	messages, err := m.loadVisibleMessages(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if existing := m.sessions[sessionID]; existing != nil {
		return existing, nil
	}
	session = &runtimeSession{messages: cloneRuntimeMessages(messages)}
	m.sessions[sessionID] = session
	return session, nil
}

// reloadSession 从仓储重新加载可见消息并刷新内存缓存。
func (m *Manager) reloadSession(
	ctx context.Context,
	sessionID string,
) (*runtimeSession, error) {
	if m.messageRepo == nil && m.compactionRepo == nil {
		return m.loadSession(ctx, sessionID)
	}
	messages, err := m.loadVisibleMessages(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: reload session %s: %w", sessionID, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.ensureSessionLocked(sessionID)
	session.messages = cloneRuntimeMessages(messages)
	return session, nil
}

// sessionContextAnchor 读取会话最近一次真实请求的用量锚。
//
// 锚只影响估算精度，读不到时退回零值即可，不阻塞轮次启动。
func (m *Manager) sessionContextAnchor(
	ctx context.Context,
	sessionID string,
) domain.ContextAnchor {
	if m.sessionRepo == nil {
		return domain.ContextAnchor{}
	}
	session, err := m.sessionRepo.Get(ctx, sessionID)
	if err != nil {
		slog.Debug(
			"context anchor unavailable",
			"session_id", sessionID,
			"error", err,
		)
		return domain.ContextAnchor{}
	}
	return session.ContextAnchor
}

// loadVisibleMessages 读取原始消息和压缩检查点，并派生模型可见消息面。
func (m *Manager) loadVisibleMessages(
	ctx context.Context,
	sessionID string,
) ([]domain.Message, error) {
	if m.messageRepo == nil {
		return nil, nil
	}
	messages, err := m.messageRepo.List(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	if m.compactionRepo == nil {
		return messages, nil
	}
	compactions, err := m.compactionRepo.List(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list compactions: %w", err)
	}
	return domain.BuildVisibleMessages(messages, compactions), nil
}

// ensureSessionLocked 在调用方已持有 m.mu 时返回或创建会话缓存。
func (m *Manager) ensureSessionLocked(sessionID string) *runtimeSession {
	session := m.sessions[sessionID]
	if session == nil {
		session = &runtimeSession{}
		m.sessions[sessionID] = session
	}
	return session
}

// sessionMessagesWith 记录本轮新增输入，并返回 Agent 本轮应接收的完整模型可见
// 会话，以及已经持久化的新增输入。
func (m *Manager) sessionMessagesWith(
	ctx context.Context,
	sessionID string,
	turnID string,
	turnSequence uint64,
	messages []domain.Message,
) ([]domain.Message, []domain.Message, error) {
	if _, err := m.reloadSession(ctx, sessionID); err != nil {
		return nil, nil, err
	}
	incoming := normalizeSessionMessages(
		sessionID,
		turnID,
		turnSequence,
		messages,
	)
	if m.messageRepo != nil {
		persisted, err := m.messageRepo.Append(ctx, incoming)
		if err != nil {
			return nil, nil, fmt.Errorf("runtime: append input messages: %w", err)
		}
		incoming = persisted
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.ensureSessionLocked(sessionID)
	session.messages = append(session.messages, incoming...)
	return cloneRuntimeMessages(session.messages), cloneRuntimeMessages(incoming), nil
}

// sessionMessages 返回会话当前模型可见消息的副本。
func (m *Manager) sessionMessages(
	ctx context.Context,
	sessionID string,
) ([]domain.Message, error) {
	session, err := m.reloadSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneRuntimeMessages(session.messages), nil
}

// appendSessionMessages 只更新内存缓存；下一步收件箱消息的持久化由 Agent 负责。
func (m *Manager) appendSessionMessages(
	sessionID string,
	turnID string,
	turnSequence uint64,
	messages []domain.Message,
) {
	if len(messages) == 0 {
		return
	}
	incoming := normalizeSessionMessages(
		sessionID,
		turnID,
		turnSequence,
		messages,
	)
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.ensureSessionLocked(sessionID)
	session.messages = append(session.messages, incoming...)
}

// recordTurnResult 只更新内存缓存；所有模型和工具消息（包括最终助手消息）的
// 持久化由 Agent 负责。
func (m *Manager) recordTurnResult(
	sessionID string,
	turnID string,
	turnSequence uint64,
	result domain.Message,
) {
	result = normalizeSessionMessage(
		sessionID,
		turnID,
		turnSequence,
		result,
	)

	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.ensureSessionLocked(sessionID)
	session.messages = append(session.messages, result)
}

// normalizeSessionMessages 逐条补齐消息的会话、轮次和标识信息。
func normalizeSessionMessages(
	sessionID string,
	turnID string,
	turnSequence uint64,
	messages []domain.Message,
) []domain.Message {
	normalized := make([]domain.Message, 0, len(messages))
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
	message domain.Message,
) domain.Message {
	message.SessionID = sessionID
	if turnID != "" {
		message.TurnID = turnID
	}
	if turnSequence > 0 {
		message.TurnSequence = turnSequence
	}
	if message.ID == "" {
		message.ID = nextRuntimeID("message")
	}
	if message.Source.Kind == "" && message.Role == domain.RoleUser {
		message.Source.Kind = domain.MessageSourceUser
	}
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now()
	}
	message.Parts = append([]domain.ContentPart(nil), message.Parts...)
	return message
}

// CreateSessionRequest 请求 Runtime 在开始轮次前创建会话。
type CreateSessionRequest struct {
	// ID 是调用方指定的会话标识；为空时由 Runtime 生成。
	ID string
	// Title 是面向用户的会话标题。
	Title string
	// WorkingDir 是创建会话时的工作目录快照，用于侧边栏按项目分组。
	WorkingDir string
	// ParentSessionID 是子 Agent 会话的父会话标识；普通会话留空。
	ParentSessionID string
	// AgentType 是会话绑定且必须提供的 Agent 类型。
	AgentType domain.AgentType
	// InitialInstruction 是会话固定的基础系统指令。
	InitialInstruction string
}

// CreateSession 创建一个新会话；持久化模式下由仓储保证标识唯一。
func (m *Manager) CreateSession(
	ctx context.Context,
	request CreateSessionRequest,
) (domain.Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sessionID := strings.TrimSpace(request.ID)
	if sessionID == "" {
		sessionID = newSessionID()
	}
	agentType := domain.AgentType(strings.TrimSpace(string(request.AgentType)))
	if agentType == "" {
		return domain.Session{}, fmt.Errorf("runtime: agent type is required")
	}
	toolRefs, err := m.sessionToolRefs(agentType)
	if err != nil {
		return domain.Session{}, err
	}

	now := time.Now()
	session := domain.Session{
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
	if m.sessionRepo != nil {
		if err := m.sessionRepo.Create(ctx, &session); err != nil {
			return domain.Session{}, fmt.Errorf("runtime: create session: %w", err)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessionRepo == nil {
		if _, exists := m.sessions[sessionID]; exists {
			return domain.Session{}, fmt.Errorf("runtime: session %s already exists", sessionID)
		}
	}
	m.sessions[sessionID] = &runtimeSession{
		agentType: agentType,
		toolRefs:  cloneToolRefs(toolRefs),
	}
	return session, nil
}

// ListSessionEntries 按最近更新时间倒序返回可切换的持久化会话及其轮次状态。
//
// 状态来自本进程内存中的轮次句柄：其他进程正在运行的会话在这份列表里
// 显示为空闲，跨进程占用在打开会话时单独检查。
func (m *Manager) ListSessionEntries(
	ctx context.Context,
	limit int,
) ([]SessionEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.sessionRepo == nil {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}
	sessions, err := m.sessionRepo.List(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("runtime: list sessions: %w", err)
	}
	entries := make([]SessionEntry, 0, len(sessions))
	for _, session := range sessions {
		// 已关闭的会话只保留历史，不再出现在可切换列表里。
		if !session.ClosedAt.IsZero() {
			continue
		}
		entries = append(entries, m.sessionEntry(session))
	}
	return entries, nil
}

// CloseSession 关闭一个会话：取消本进程内在跑的轮次，并写入关闭时间。
//
// 关闭只标记 closed_at，不删除只追加的消息历史；关闭后会话不再出现在
// 会话列表里。
func (m *Manager) CloseSession(ctx context.Context, sessionID string) error {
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
	if m.sessionRepo == nil {
		return fmt.Errorf("runtime: session repository is not configured")
	}
	if _, err := m.sessionRepo.Get(ctx, sessionID); err != nil {
		return fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}
	m.cancelSessionTurns(sessionID)
	if err := m.sessionRepo.Close(ctx, sessionID, time.Now()); err != nil {
		return fmt.Errorf("runtime: close session: %w", err)
	}
	return nil
}

// LoadSession 返回持久化会话及其全部原始消息，用于重绘历史界面。
func (m *Manager) LoadSession(
	ctx context.Context,
	sessionID string,
) (SessionSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return SessionSnapshot{}, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return SessionSnapshot{}, fmt.Errorf("runtime: session id is required")
	}
	if m.sessionRepo == nil {
		return SessionSnapshot{}, fmt.Errorf(
			"runtime: session repository is not configured",
		)
	}

	session, err := m.sessionRepo.Get(ctx, sessionID)
	if err != nil {
		return SessionSnapshot{}, fmt.Errorf(
			"runtime: load session %s: %w",
			sessionID,
			err,
		)
	}
	var messages []domain.Message
	if m.messageRepo != nil {
		messages, err = m.messageRepo.List(ctx, sessionID)
		if err != nil {
			return SessionSnapshot{}, fmt.Errorf(
				"runtime: list session messages %s: %w",
				sessionID,
				err,
			)
		}
	}
	return SessionSnapshot{
		Session:   *session,
		Messages:  cloneRuntimeMessages(messages),
		Occupancy: m.sessionOccupancy(ctx, sessionID),
	}, nil
}

// sessionOccupancy 读取会话占用；读取失败只记录告警，不影响历史加载。
func (m *Manager) sessionOccupancy(
	ctx context.Context,
	sessionID string,
) SessionOccupancy {
	occupancy, err := m.SessionOccupancy(ctx, sessionID)
	if err != nil {
		slog.Warn(
			"session occupancy unavailable",
			"session_id", sessionID,
			"error", err,
		)
		return SessionOccupancy{}
	}
	return occupancy
}

// requireSession 确认会话存在，并同步持久化仓储中的轮次计数。
func (m *Manager) requireSession(ctx context.Context, sessionID string) error {
	if m.sessionRepo == nil {
		return nil
	}
	session, err := m.sessionRepo.Get(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("runtime: load session %s: %w", sessionID, err)
	}
	m.mu.Lock()
	runtimeSession := m.ensureSessionLocked(sessionID)
	runtimeSession.turnCount = session.TurnCount
	runtimeSession.agentType = session.AgentType
	runtimeSession.toolRefs = cloneToolRefs(session.ToolRefs)
	runtimeSession.workingDir = session.WorkingDir
	m.mu.Unlock()
	return nil
}

// sessionWorkingDirectory 返回会话记录的工作目录；没有记录时返回空并回退默认目录。
func (m *Manager) sessionWorkingDirectory(sessionID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	session, exists := m.sessions[sessionID]
	if !exists {
		return ""
	}
	return session.workingDir
}

// allocateTurnSequence 为会话分配下一个单调递增的轮次序号。
func (m *Manager) allocateTurnSequence(
	ctx context.Context,
	sessionID string,
) (uint64, error) {
	if m.sessionRepo != nil {
		sequence, err := m.sessionRepo.NextTurnSequence(ctx, sessionID)
		if err != nil {
			return 0, fmt.Errorf("runtime: allocate turn sequence: %w", err)
		}
		m.mu.Lock()
		m.ensureSessionLocked(sessionID).turnCount = sequence
		m.mu.Unlock()
		return sequence, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.ensureSessionLocked(sessionID)
	session.turnCount++
	return session.turnCount, nil
}

// cloneRuntimeMessages 复制消息及其分段切片，避免缓存被调用方修改。
func cloneRuntimeMessages(messages []domain.Message) []domain.Message {
	cloned := make([]domain.Message, len(messages))
	for index, message := range messages {
		message.Parts = append([]domain.ContentPart(nil), message.Parts...)
		cloned[index] = message
	}
	return cloned
}
