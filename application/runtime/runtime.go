// Package runtime 保存内核实例的共享运行状态、轮次句柄与并发原语。
//
// 各用例包共用一份 State；锁、内存索引与名额只在这里维护。用例包之间通过本包
// 的句柄和查询协作，不互相持有内部字段。
package runtime

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/application/tool"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// ToolReadiness 报告工具集合是否已经加载完成。
//
// 内核在轮次接受之前用它判断工具是否还在后台加载：加载期间启动轮次，模型会
// 拿到半注册的工具集。正确性放在用例层，界面上的拦截只是提前提示。
type ToolReadiness interface {
	// ToolsLoading 报告工具集合是否仍在加载。
	ToolsLoading() bool
}

// AgentRegistration 描述注册到内核的 Agent。
type AgentRegistration struct {
	// Type 是会话选择该 Agent 时使用的类型。
	Type agentsession.AgentType
	// Agent 是可启动轮次的 Agent 实现。
	Agent agent.Agent
	// Tools 是该 Agent 的默认函数工具目录，用于生成和恢复会话工具引用；
	// 注册后应保持稳定。
	Tools *tool.ToolRegistry
	// NewAgent 使用会话恢复出的工具注册表构建 Agent；没有持久化工具引用时
	// 才允许为空并复用 Agent。
	NewAgent func(tools *tool.ToolRegistry) (agent.Agent, error)
}

// Session 是会话用例在内存里的缓存：模型可见消息、轮次计数与绑定。
type Session struct {
	// TurnCount 是会话最近分配的轮次序号。
	TurnCount uint64
	// Messages 是当前模型可见且已组装好的会话消息。
	Messages []convmessage.Message
	// AgentType 是会话绑定的 Agent 类型。
	AgentType agentsession.AgentType
	// ToolRefs 是按顺序保存的函数工具引用。
	ToolRefs []agentsession.ToolRef
	// WorkingDir 是会话创建时记录的工作目录，供工具解析相对路径。
	WorkingDir string
}

// State 保存同一内核的并发索引与运行状态，各用例共享它的指针。
type State struct {
	// Mu 保护内核的内存索引和缓存。
	Mu sync.RWMutex
	// SendMu 串行化跨 Agent 消息的“检查运行状态并启动后续轮次”。
	SendMu sync.Mutex
	// Agents 按类型保存已注册的 Agent；读写须持 Mu。
	Agents map[agentsession.AgentType]AgentRegistration
	// TurnHandles 按轮次标识保存活跃或近期轮次的句柄；读写须持 Mu。
	TurnHandles map[string]*TurnHandle
	// Sessions 缓存会话的模型可见消息和轮次计数；读写须持 Mu。
	Sessions map[string]*Session
	// Children 保存父轮次到直接子轮次的索引，用于递归等待；读写须持 Mu。
	Children map[string]map[string]struct{}
	// SessionStarts 记录正在启动、尚未登记轮次句柄的会话，用于在本进程内
	// 串行化同一会话的轮次；读写须持 Mu。
	SessionStarts map[string]struct{}
	// Tools 报告工具集合是否仍在加载；为空时视为就绪；读写须持 Mu。
	Tools ToolReadiness
	// InstanceID 标识接受轮次的内核实例。
	InstanceID string
	// Stopping 表示进程已经进入退出流程：整个内核不再自动开新轮次；读写须持 Mu。
	Stopping bool
}

// NewState 初始化一份空的内存索引。
func NewState() *State {
	return &State{
		Agents:        make(map[agentsession.AgentType]AgentRegistration),
		TurnHandles:   make(map[string]*TurnHandle),
		Sessions:      make(map[string]*Session),
		Children:      make(map[string]map[string]struct{}),
		SessionStarts: make(map[string]struct{}),
		InstanceID:    NextID("instance"),
	}
}

// SetTools 注入工具就绪端口；未注入时视为工具已就绪。
//
// 装配阶段调用一次。调用方负责持有 Mu。
func (s *State) SetTools(readiness ToolReadiness) {
	s.Tools = readiness
}

// ToolsLoading 报告工具集合是否仍在加载；未注入端口时视为就绪。
func (s *State) ToolsLoading() bool {
	s.Mu.RLock()
	readiness := s.Tools
	s.Mu.RUnlock()
	if readiness == nil {
		return false
	}
	return readiness.ToolsLoading()
}

// IsStopping 报告进程是否已经进入退出流程。
func (s *State) IsStopping() bool {
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.Stopping
}

// BeginShutdown 标记退出流程开始：此后不再自动开新轮次。
func (s *State) BeginShutdown() {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.Stopping = true
}

// RegisterAgent 注册一个类型唯一的 Agent。
func (s *State) RegisterAgent(registration AgentRegistration) error {
	if registration.Agent == nil {
		return fmt.Errorf("runtime: registration agent is nil")
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if _, exists := s.Agents[registration.Type]; exists {
		return fmt.Errorf(
			"%w: %s",
			apperrors.ErrRuntimeAgentAlreadyRegistered,
			registration.Type,
		)
	}
	s.Agents[registration.Type] = registration
	return nil
}

// EnsureSession 返回或创建会话缓存。调用方必须持有 Mu 写锁。
func (s *State) EnsureSession(sessionID string) *Session {
	session := s.Sessions[sessionID]
	if session == nil {
		session = &Session{}
		s.Sessions[sessionID] = session
	}
	return session
}

// ReserveSessionTurn 取得会话在本进程内的轮次名额。
//
// 同一会话已有启动中的轮次或运行中的轮次时返回 ErrRuntimeSessionBusy：拿不到
// 名额就不启动，交给调用方决定怎么提示，不排队或改义成插话。句柄状态在内核锁
// 之外读取：入队回调会持有轮次锁再取内核锁，反过来加锁会死锁。
func (s *State) ReserveSessionTurn(sessionID string) error {
	s.Mu.Lock()
	if _, exists := s.SessionStarts[sessionID]; exists {
		s.Mu.Unlock()
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeSessionBusy, sessionID)
	}
	s.SessionStarts[sessionID] = struct{}{}
	handles := make([]*TurnHandle, 0, len(s.TurnHandles))
	for _, handle := range s.TurnHandles {
		if handle.Info().SessionID == sessionID {
			handles = append(handles, handle)
		}
	}
	s.Mu.Unlock()

	for _, handle := range handles {
		if handle.Status().IsTerminal() {
			continue
		}
		s.ReleaseSessionTurnReservation(sessionID)
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeSessionBusy, sessionID)
	}
	return nil
}

// ReleaseSessionTurnReservation 归还会话在本进程内的轮次名额。
func (s *State) ReleaseSessionTurnReservation(sessionID string) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	delete(s.SessionStarts, sessionID)
}

// CancelSessionTurns 取消会话中所有仍在运行的轮次。
func (s *State) CancelSessionTurns(sessionID string) {
	handles := s.sessionTurnHandles(sessionID)
	for _, handle := range handles {
		if handle.Status() != agentturn.TurnStatusRunning {
			continue
		}
		_ = handle.Cancel()
	}
}

// LatestRunningTurn 返回指定会话最近启动且仍在运行的轮次。
func (s *State) LatestRunningTurn(sessionID string) *TurnHandle {
	handles := s.sessionTurnHandles(sessionID)
	var latest *TurnHandle
	for _, handle := range handles {
		if handle.Status() != agentturn.TurnStatusRunning {
			continue
		}
		if latest == nil || handle.StartedAt().After(latest.StartedAt()) {
			latest = handle
		}
	}
	return latest
}

// SessionTurnStatus 返回会话最近一个轮次的状态。
//
// 只要还有运行中的轮次就返回 running，避免列表把仍在执行的子代理显示成空闲。
func (s *State) SessionTurnStatus(sessionID string) agentturn.TurnStatus {
	handles := s.sessionTurnHandles(sessionID)
	running := false
	var latest *TurnHandle
	for _, handle := range handles {
		status := handle.Status()
		if status == agentturn.TurnStatusRunning || status == agentturn.TurnStatusAccepted {
			running = true
		}
		if latest == nil || handle.StartedAt().After(latest.StartedAt()) {
			latest = handle
		}
	}
	if running {
		return agentturn.TurnStatusRunning
	}
	if latest != nil {
		return latest.Status()
	}
	return ""
}

// sessionTurnHandles 复制指定会话的轮次句柄，先释放内核锁再读句柄状态，
// 避免和入队回调形成反向加锁。
func (s *State) sessionTurnHandles(sessionID string) []*TurnHandle {
	s.Mu.RLock()
	handles := make([]*TurnHandle, 0, len(s.TurnHandles))
	for _, handle := range s.TurnHandles {
		if handle.Info().SessionID == sessionID {
			handles = append(handles, handle)
		}
	}
	s.Mu.RUnlock()
	return handles
}

// RunningTurnHandles 返回本进程仍在运行的轮次句柄。
func (s *State) RunningTurnHandles() []*TurnHandle {
	s.Mu.RLock()
	handles := make([]*TurnHandle, 0, len(s.TurnHandles))
	for _, handle := range s.TurnHandles {
		handles = append(handles, handle)
	}
	s.Mu.RUnlock()

	running := make([]*TurnHandle, 0, len(handles))
	for _, handle := range handles {
		// 句柄状态在内核锁之外读取，避免和入队回调形成反向加锁。
		if !handle.Status().IsTerminal() {
			running = append(running, handle)
		}
	}
	return running
}

// NextID 生成带前缀的随机标识，失败时回退到纳秒时间戳。
func NextID(prefix string) string {
	var value [12]byte
	if _, err := rand.Read(value[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(value[:])
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

// CloneMessages 复制消息切片及其分段，避免缓存被调用方修改。
func CloneMessages(messages []convmessage.Message) []convmessage.Message {
	cloned := make([]convmessage.Message, len(messages))
	for index, message := range messages {
		message.Parts = append([]convmessage.ContentPart(nil), message.Parts...)
		cloned[index] = message
	}
	return cloned
}
