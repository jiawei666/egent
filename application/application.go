// Package application 装配内核用例，管理 Agent 注册与内核生命周期。
//
// 会话、轮次、目标、事件、协作与上下文六个用例各自成包，共享一份运行时状态；
// 本包只负责把它们接在一起，不实现用例行为。
package application

import (
	"fmt"

	"github.com/jiawei666/egent/application/collaboration"
	"github.com/jiawei666/egent/application/events"
	"github.com/jiawei666/egent/application/goals"
	"github.com/jiawei666/egent/application/modelcontext"
	"github.com/jiawei666/egent/application/runtime"
	"github.com/jiawei666/egent/application/sessions"
	"github.com/jiawei666/egent/application/turns"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convhistory "github.com/jiawei666/egent/domain/conversation/history"
	convcontext "github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// AgentRegistration 描述注册到内核的 Agent。
type AgentRegistration = runtime.AgentRegistration

// ToolReadiness 报告工具集合是否已经加载完成。
//
// 内核在轮次接受之前用它判断工具是否还在后台加载：加载期间启动轮次，模型会
// 拿到半注册的工具集。正确性放在用例层，界面上的拦截只是提前提示。
type ToolReadiness = runtime.ToolReadiness

// Manager 装配各用例，管理 Agent 注册与内核生命周期。
type Manager struct {
	// state 是本实例唯一的运行状态，六个用例共用它。
	state *runtime.State
	// Sessions 管理会话、会话树和消息历史。
	Sessions *sessions.Sessions
	// Turns 管理轮次接受、执行、插话与结算。
	Turns *turns.Turns
	// Goals 管理目标及自动续行。
	Goals *goals.Goals
	// Events 订阅和广播会话事件。
	Events *events.Events
	// Collaboration 管理子 Agent 与跨会话投递。
	Collaboration *collaboration.Collaboration
	// ModelContext 估算与压缩会话上下文。
	ModelContext *modelcontext.ModelContext
}

// State 返回共享的运行时状态，供需要绑定中间件或检查退出状态的宿主读取。
func (m *Manager) State() *runtime.State {
	return m.state
}

// NewManager 创建一个仅使用内存状态的内核。
func NewManager() *Manager {
	return NewManagerWithRepositories(nil, nil, nil, nil, nil, nil, nil)
}

// NewManagerWithRepositories 创建由显式仓储支持的内核。
//
// 仓储全部传 nil 时仅使用内存。目标仓储为空时关闭自动续行。
func NewManagerWithRepositories(
	sessionStore agentsession.SessionStore,
	messageStore convhistory.MessageStore,
	checkpointStore convcontext.CheckpointStore,
	goalStore agentsession.GoalStore,
	todoStore agentturn.TodoStore,
	turnAcceptor turns.TurnAcceptor,
	pendingStore agentturn.PendingInputStore,
) *Manager {
	state := runtime.NewState()
	sessionCases := sessions.New(state, sessionStore, messageStore, checkpointStore)
	eventHub := events.New()
	turnCases := turns.New(
		state,
		sessionCases,
		eventHub,
		turnAcceptor,
		agentturn.NewTurns(turnAcceptor),
		agentturn.NewTodos(todoStore),
		agentturn.NewPendingInputs(pendingStore),
	)
	// 目标与轮次互相需要：目标续行要启动轮次，轮次结算又要问目标能否续行。
	// 先建轮次用例，再把它的启动端口注入目标用例，避免两个包互相导入。
	goalCases := goals.New(agentsession.NewGoals(goalStore, sessionStore), state.IsStopping)
	goalCases.SetStarter(turnCases)
	turnCases.SetGoals(goalCases)
	return &Manager{
		state:         state,
		Sessions:      sessionCases,
		Turns:         turnCases,
		Goals:         goalCases,
		Events:        eventHub,
		Collaboration: collaboration.New(state, sessionCases, turnCases),
		ModelContext:  modelcontext.New(state, sessionCases),
	}
}

// SetToolReadiness 注入工具就绪端口；未注入时视为工具已就绪。
//
// 装配阶段调用一次。读取时在内核锁内拿取值、在锁外调用端口，避免把宿主的
// 锁带进内核的锁顺序里。
func (m *Manager) SetToolReadiness(readiness ToolReadiness) {
	m.state.Mu.Lock()
	defer m.state.Mu.Unlock()
	m.state.SetTools(readiness)
}

// RegisterAgent 注册一个类型唯一的 Agent。
func (m *Manager) RegisterAgent(registration AgentRegistration) error {
	if registration.Type == "" {
		return fmt.Errorf("runtime: agent type is required")
	}
	return m.state.RegisterAgent(registration)
}

// InstanceID 返回接受轮次的内核实例标识。
func (m *Manager) InstanceID() string {
	return m.state.InstanceID
}
