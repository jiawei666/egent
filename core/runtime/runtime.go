// Package runtime 编排 Agent 轮次、会话历史、持久化和多订阅者事件广播。
package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jiawei666/egent/core/agent"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// AgentRegistration 描述注册到 Runtime 的 Agent。
type AgentRegistration struct {
	// Type 是会话选择该 Agent 时使用的类型。
	Type domain.AgentType
	// Agent 是可启动轮次的 Agent 实现。
	Agent agent.Agent
	// Tools 是该 Agent 的默认函数工具目录，用于生成和恢复会话工具引用；
	// 注册后应保持稳定。
	Tools *domain.ToolRegistry
	// NewAgent 使用会话恢复出的工具注册表构建 Agent；没有持久化工具引用时
	// 才允许为空并复用 Agent。
	NewAgent func(tools *domain.ToolRegistry) (agent.Agent, error)
}

// Manager 协调轮次运行，并通过仓储持久化会话、消息和压缩检查点。
type Manager struct {
	// mu 保护 Runtime 的内存索引和缓存。
	mu sync.RWMutex
	// sendMu 串行化跨 Agent 消息的“检查运行状态并启动后续轮次”。
	sendMu sync.Mutex
	// agents 按类型保存已注册的 Agent。
	agents map[domain.AgentType]AgentRegistration
	// turnHandles 按轮次标识保存活跃或近期轮次的句柄。
	turnHandles map[string]*TurnHandle
	// sessions 缓存会话的模型可见消息和轮次计数。
	sessions map[string]*runtimeSession
	// children 保存父轮次到直接子轮次的索引，用于递归等待。
	children map[string]map[string]struct{}
	// eventHubs 按会话标识保存多订阅者事件 Hub。
	eventHubs map[string]*sessionEventHub
	// sessionStarts 记录正在启动、尚未登记轮次句柄的会话，用于在本进程内
	// 串行化同一会话的轮次。
	sessionStarts map[string]struct{}
	// leaseKeepers 保存每个会话心跳协程的停止信号。
	leaseKeepers map[string]chan struct{}
	// sessionRepo 是会话事实的持久化仓储。
	sessionRepo domain.SessionRepository
	// messageRepo 是原始消息的持久化仓储。
	messageRepo domain.MessageRepository
	// compactionRepo 是上下文压缩检查点的持久化仓储。
	compactionRepo domain.CompactionRepository
	// leaseRepo 是跨进程会话占用仓储；为空时只在本进程内协调。
	// 它在构造时注入，之后不再变更，因此读取不需要加锁。
	leaseRepo domain.SessionLeaseRepository
	// goalRepo 是 goal 自动续行使用的仓储；为空时关闭续行。
	goalRepo domain.GoalRepository
	// todoRepo 是会话清单仓储；为空时轮次开始不清空清单。
	todoRepo domain.TodoRepository
	// ownerID 是本进程实例标识，用于标记并区分会话占用。
	ownerID string
	// pid 是当前进程号，写进会话占用供其他进程提示。
	pid int

	// stopping 表示进程已经进入退出流程：整个 Runtime 不再自动开新轮次。
	stopping bool
}

// NewManager 创建一个仅使用内存状态的 Runtime。
func NewManager() *Manager {
	return NewManagerWithRepositories(nil, nil, nil, nil, nil, nil)
}

// NewManagerWithRepositories 创建由显式仓储支持的 Runtime。
//
// 仓储传 nil 时保持仅使用内存的行为，便于测试或无持久化运行；会话占用仓储
// 为空时只做本进程内的轮次协调，不做跨进程避让；goal 仓储为空时关闭自动
// 续行，多轮全部由人驱动。
func NewManagerWithRepositories(
	sessions domain.SessionRepository,
	messages domain.MessageRepository,
	compactions domain.CompactionRepository,
	leases domain.SessionLeaseRepository,
	goals domain.GoalRepository,
	todos domain.TodoRepository,
) *Manager {
	return &Manager{
		agents:         make(map[domain.AgentType]AgentRegistration),
		turnHandles:    make(map[string]*TurnHandle),
		sessions:       make(map[string]*runtimeSession),
		children:       make(map[string]map[string]struct{}),
		eventHubs:      make(map[string]*sessionEventHub),
		sessionStarts:  make(map[string]struct{}),
		leaseKeepers:   make(map[string]chan struct{}),
		sessionRepo:    sessions,
		messageRepo:    messages,
		compactionRepo: compactions,
		leaseRepo:      leases,
		goalRepo:       goals,
		todoRepo:       todos,
		ownerID:        newLeaseOwner(),
		pid:            currentProcessID(),
	}
}

// RegisterAgent 注册一个类型唯一的 Agent。
func (m *Manager) RegisterAgent(registration AgentRegistration) error {
	if registration.Agent == nil {
		return fmt.Errorf("runtime: registration agent is nil")
	}
	agentType := domain.AgentType(strings.TrimSpace(string(registration.Type)))
	if agentType == "" {
		return fmt.Errorf("runtime: agent type is required")
	}
	registration.Type = agentType

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.agents[agentType]; exists {
		return fmt.Errorf(
			"%w: %s",
			apperrors.ErrRuntimeAgentAlreadyRegistered,
			agentType,
		)
	}
	m.agents[agentType] = registration
	return nil
}

// StartTurn 创建并异步启动一个 Agent 轮次。
func (m *Manager) StartTurn(
	ctx context.Context,
	request StartTurnRequest,
) (*TurnHandle, error) {
	return m.startTurn(ctx, request, true)
}

// startTurn 完成会话校验、历史组装、持久化和轮次句柄注册。
func (m *Manager) startTurn(
	ctx context.Context,
	request StartTurnRequest,
	recordInput bool,
) (*TurnHandle, error) {
	if ctx == nil {
		return nil, fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.SessionID) == "" {
		return nil, fmt.Errorf("runtime: session id is required")
	}
	if recordInput && len(request.Input.Messages) == 0 {
		return nil, fmt.Errorf("runtime: at least one input message is required")
	}

	if request.ParentTurnID != "" {
		m.mu.RLock()
		if _, ok := m.turnHandles[request.ParentTurnID]; !ok {
			m.mu.RUnlock()
			return nil, fmt.Errorf(
				"%w: parent turn %s",
				apperrors.ErrRuntimeTurnNotFound,
				request.ParentTurnID,
			)
		}
		m.mu.RUnlock()
	}

	if err := m.requireSession(ctx, request.SessionID); err != nil {
		return nil, err
	}
	agentType, sessionAgent, err := m.prepareSessionAgent(
		request.SessionID,
	)
	if err != nil {
		return nil, err
	}
	turnID := newTurnID()
	// 同一会话在本进程内只允许一个轮次，这是进程内不变量，用内存判断即可；
	// 会话占用表只负责跨进程协调。
	if err := m.reserveSessionTurn(request.SessionID); err != nil {
		slog.Warn(
			"turn start refused",
			"session_id", request.SessionID,
			"turn_id", turnID,
			"error", err,
		)
		return nil, err
	}
	reserved := true
	defer func() {
		if reserved {
			m.releaseSessionTurnReservation(request.SessionID)
		}
	}()

	// 先取得会话占用再写任何持久化数据：被其他进程占用时不能留下轮次序号
	// 和本轮输入，否则会话会凭空多出一条没有执行的轮次。
	if err := m.acquireSessionLease(ctx, request.SessionID); err != nil {
		slog.Warn(
			"turn start refused",
			"session_id", request.SessionID,
			"turn_id", turnID,
			"error", err,
		)
		return nil, err
	}
	// 占用由心跳协程维护：轮次启动失败也已经碰过这个会话，交给心跳协程
	// 续命，随进程退出统一释放。
	leaseOwned := true
	defer func() {
		if leaseOwned {
			m.startLeaseKeeper(request.SessionID)
		}
	}()

	turnSequence, err := m.allocateTurnSequence(ctx, request.SessionID)
	if err != nil {
		return nil, err
	}

	info := TurnInfo{
		TurnID:       turnID,
		TurnSequence: turnSequence,
		ParentTurnID: request.ParentTurnID,
		SessionID:    request.SessionID,
		AgentType:    agentType,
	}
	slog.Info(
		"turn starting",
		"session_id", request.SessionID,
		"turn_id", turnID,
		"turn_sequence", turnSequence,
		"agent_type", agentType,
		"parent_turn_id", request.ParentTurnID,
	)
	// 清单只描述本轮要做什么：新一轮开始就先清空，模型自己重写。
	m.clearSessionTodos(ctx, request.SessionID)

	// 公共调用方只传本轮新增输入；后续轮次复用入队时已经记录的消息。
	input := request.Input
	input.TurnID = turnID
	input.SessionID = request.SessionID
	input.AgentType = agentType
	input.ParentTurnID = request.ParentTurnID
	input.TurnSequence = turnSequence
	input.WorkingDirectory = m.sessionWorkingDirectory(request.SessionID)
	input.GoalTurn = request.Input.GoalTurn
	if recordInput {
		messages, added, err := m.sessionMessagesWith(
			ctx,
			request.SessionID,
			turnID,
			turnSequence,
			input.Messages,
		)
		if err != nil {
			return nil, err
		}
		input.Messages = messages
		input.NewMessages = added
	} else {
		messages, err := m.sessionMessages(ctx, request.SessionID)
		if err != nil {
			return nil, err
		}
		input.Messages = messages
	}
	if len(input.Messages) == 0 {
		return nil, fmt.Errorf("runtime: at least one input message is required")
	}
	input.ContextAnchor = m.sessionContextAnchor(ctx, request.SessionID)

	inbox := domain.NewMessageInbox()
	input.Inbox = inbox
	stream, err := sessionAgent.Turn(ctx, input)
	if err != nil {
		slog.Error(
			"turn start failed",
			"session_id", request.SessionID,
			"turn_id", turnID,
			"turn_sequence", turnSequence,
			"agent_type", agentType,
			"error", err,
		)
		return nil, fmt.Errorf("runtime: start turn: %w", err)
	}

	m.mu.Lock()
	session := m.ensureSessionLocked(request.SessionID)
	session.turnCount = turnSequence
	handle := newTurnHandle(
		info,
		stream,
		inbox,
		m.handleTurnFinished,
		func(target domain.InboxTarget, messages []domain.Message) {
			if target == domain.InboxNextStep {
				m.appendSessionMessages(
					request.SessionID,
					turnID,
					turnSequence,
					messages,
				)
			}
		},
	)
	m.turnHandles[turnID] = handle
	if request.ParentTurnID != "" {
		if m.children[request.ParentTurnID] == nil {
			m.children[request.ParentTurnID] = make(map[string]struct{})
		}
		m.children[request.ParentTurnID][turnID] = struct{}{}
	}
	m.mu.Unlock()
	// 句柄已经登记，运行状态改由 turnHandles 反映；占用跟随心跳协程，
	// 由进程退出（Shutdown）统一释放，崩溃时依靠心跳过期。
	leaseOwned = false
	m.startLeaseKeeper(request.SessionID)
	m.releaseSessionTurnReservation(request.SessionID)
	reserved = false
	slog.Info(
		"turn started",
		"session_id", request.SessionID,
		"turn_id", turnID,
		"turn_sequence", turnSequence,
		"agent_type", agentType,
		"parent_turn_id", request.ParentTurnID,
	)
	go m.drainTurn(handle)
	return handle, nil
}

// reserveSessionTurn 取得会话在本进程内的轮次名额。
//
// 同一会话已有启动中的轮次或运行中的轮次时返回 ErrRuntimeSessionBusy：拿不到
// 名额就不启动，交给调用方决定怎么提示，不在 Runtime 里排队或改义成插话。
// 句柄状态在 Runtime 锁之外读取：入队回调会持有轮次锁再取 Runtime 锁，
// 反过来加锁会死锁。
func (m *Manager) reserveSessionTurn(sessionID string) error {
	m.mu.Lock()
	if _, exists := m.sessionStarts[sessionID]; exists {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeSessionBusy, sessionID)
	}
	m.sessionStarts[sessionID] = struct{}{}
	handles := make([]*TurnHandle, 0, len(m.turnHandles))
	for _, handle := range m.turnHandles {
		if handle.info.SessionID == sessionID {
			handles = append(handles, handle)
		}
	}
	m.mu.Unlock()

	for _, handle := range handles {
		if isTerminalTurnStatus(handle.Status()) {
			continue
		}
		m.releaseSessionTurnReservation(sessionID)
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeSessionBusy, sessionID)
	}
	return nil
}

// releaseSessionTurnReservation 归还会话在本进程内的轮次名额。
func (m *Manager) releaseSessionTurnReservation(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessionStarts, sessionID)
}

// StartTurns 并发启动一组轮次；任一轮次启动失败时取消本批次已启动轮次。
func (m *Manager) StartTurns(
	ctx context.Context,
	requests []StartTurnRequest,
) ([]*TurnHandle, error) {
	if ctx == nil {
		return nil, fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	handles := make([]*TurnHandle, len(requests))
	errs := make([]error, len(requests))
	var waitGroup sync.WaitGroup
	for index, request := range requests {
		waitGroup.Add(1)
		go func(index int, request StartTurnRequest) {
			defer waitGroup.Done()
			handles[index], errs[index] = m.StartTurn(ctx, request)
		}(index, request)
	}
	waitGroup.Wait()

	for _, err := range errs {
		if err == nil {
			continue
		}
		for _, started := range handles {
			if started != nil {
				_ = m.CancelTurn(context.Background(), started.Info().TurnID)
			}
		}
		return nil, err
	}
	return handles, nil
}

// Interject 向运行中的轮次收件箱注入输入。
func (m *Manager) Interject(ctx context.Context, request InterjectRequest) error {
	if ctx == nil {
		return fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(request.TurnID) == "" {
		return fmt.Errorf("runtime: turn id is required")
	}
	if len(request.Input.Messages) == 0 {
		return fmt.Errorf("runtime: at least one input message is required")
	}
	target := request.Target
	if target == "" {
		target = domain.InboxNextStep
	}
	if target != domain.InboxNextStep && target != domain.InboxNextTurn {
		return fmt.Errorf("runtime: invalid inbox target %q", target)
	}

	m.mu.RLock()
	handle, exists := m.turnHandles[request.TurnID]
	m.mu.RUnlock()
	if !exists {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, request.TurnID)
	}

	messages := append([]domain.Message(nil), request.Input.Messages...)
	for index := range messages {
		if messages[index].Source.Kind == "" {
			messages[index].Source.Kind = domain.MessageSourceUser
		}
	}
	if err := handle.enqueue(target, messages...); err != nil {
		slog.Warn(
			"turn input rejected",
			"session_id", handle.info.SessionID,
			"turn_id", request.TurnID,
			"target", target,
			"error", err,
		)
		return err
	}
	slog.Info(
		"turn input queued",
		"session_id", handle.info.SessionID,
		"turn_id", request.TurnID,
		"target", target,
	)
	return nil
}

// CancelTurn 取消一个尚未结束的轮次。
func (m *Manager) CancelTurn(ctx context.Context, turnID string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if strings.TrimSpace(turnID) == "" {
		return fmt.Errorf("runtime: turn id is required")
	}

	m.mu.RLock()
	handle, exists := m.turnHandles[turnID]
	m.mu.RUnlock()
	if !exists {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, turnID)
	}
	return handle.cancel()
}

// ResumeTurn 从检查点恢复轮次；当前实现尚未支持。
func (m *Manager) ResumeTurn(
	_ context.Context,
	_ Checkpoint,
) (*TurnHandle, error) {
	return nil, fmt.Errorf("%w: resume turn", apperrors.ErrRuntimeNotImplemented)
}

// TurnCount 返回会话已经分配的轮次数量。
func (m *Manager) TurnCount(ctx context.Context, sessionID string) (uint64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if strings.TrimSpace(sessionID) == "" {
		return 0, fmt.Errorf("runtime: session id is required")
	}
	if m.sessionRepo != nil {
		session, err := m.sessionRepo.Get(ctx, sessionID)
		if err != nil {
			return 0, fmt.Errorf("runtime: load session %s: %w", sessionID, err)
		}
		return session.TurnCount, nil
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	session := m.sessions[sessionID]
	if session == nil {
		return 0, nil
	}
	return session.turnCount, nil
}
