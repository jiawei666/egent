package sessions

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/application/runtime"
	"github.com/jiawei666/egent/application/tool"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// buildSessionToolRegistry 按持久化顺序从当前工具目录恢复会话工具。
//
// 目录中不存在的工具会被跳过并记录告警，剩余工具保持原顺序。
func buildSessionToolRegistry(
	catalog *tool.ToolRegistry,
	refs []agentsession.ToolRef,
) (*tool.ToolRegistry, error) {
	restored, skipped := agentsession.RestorableToolRefs(refs, catalog.Has)
	for _, ref := range skipped {
		switch {
		case ref.Kind != "" && ref.Kind != agentsession.ToolKindFunction:
			slog.Warn("session tool kind is not supported", "tool", ref.Name, "kind", ref.Kind)
		case catalog == nil:
			slog.Warn("session tool is not available", "tool", ref.Name)
		default:
			if _, exists := catalog.Lookup(ref.Name); exists {
				slog.Warn("session tool ref is duplicated", "tool", ref.Name)
			} else {
				slog.Warn("session tool is not available", "tool", ref.Name)
			}
		}
	}
	tools := make([]tool.Tool, 0, len(restored))
	for _, ref := range restored {
		tool, _ := catalog.Lookup(ref.Name)
		tools = append(tools, tool)
	}
	registry, err := tool.NewToolRegistry(tools...)
	if err != nil {
		return nil, fmt.Errorf("runtime: build session tools: %w", err)
	}
	return registry, nil
}

// newSessionAgent 使用恢复出的工具注册表构建会话 Agent。
//
// 没有工厂且工具为空时复用默认实例；存在工具引用时必须有工厂，
// 避免静默换回默认工具集合。
func newSessionAgent(
	registration runtime.AgentRegistration,
	refs []agentsession.ToolRef,
) (agent.Agent, error) {
	if registration.NewAgent == nil {
		if len(refs) == 0 {
			return registration.Agent, nil
		}
		return nil, fmt.Errorf(
			"runtime: agent type %q cannot restore persisted session tools without a factory",
			registration.Type,
		)
	}
	registry, err := buildSessionToolRegistry(registration.Tools, refs)
	if err != nil {
		return nil, err
	}
	sessionAgent, err := registration.NewAgent(registry)
	if err != nil {
		return nil, fmt.Errorf("runtime: create session agent: %w", err)
	}
	if sessionAgent == nil {
		return nil, fmt.Errorf("runtime: create session agent: agent is nil")
	}
	return sessionAgent, nil
}

// PrepareSessionAgent 在工具就绪后按创建会话时保存的快照恢复本轮 Agent。
func (m *Sessions) PrepareSessionAgent(sessionID string, agentType agentsession.AgentType) (agent.Agent, error) {
	registration, err := m.AgentRegistration(agentType)
	if err != nil {
		return nil, err
	}
	m.state.Mu.RLock()
	refs := m.state.Sessions[sessionID].ToolRefs
	m.state.Mu.RUnlock()
	return newSessionAgent(registration, refs)
}

// SessionAgentType 返回会话绑定的 Agent 类型，不做任何实例构建。
func (m *Sessions) SessionAgentType(
	sessionID string,
) (agentsession.AgentType, error) {
	m.state.Mu.RLock()
	cached := m.state.Sessions[sessionID]
	bound := agentsession.AgentType("")
	if cached != nil {
		bound = cached.AgentType
	}
	m.state.Mu.RUnlock()

	agentType := agentsession.AgentType(strings.TrimSpace(string(bound)))
	if agentType == "" {
		return "", fmt.Errorf(
			"runtime: session %s has no agent type binding",
			sessionID,
		)
	}
	return agentType, nil
}

// AgentRegistration 返回指定 Agent 类型的注册项。
func (m *Sessions) AgentRegistration(
	agentType agentsession.AgentType,
) (runtime.AgentRegistration, error) {
	m.state.Mu.RLock()
	registration, exists := m.state.Agents[agentType]
	m.state.Mu.RUnlock()
	if !exists {
		return runtime.AgentRegistration{}, fmt.Errorf(
			"%w: %s",
			apperrors.ErrRuntimeAgentNotFound,
			agentType,
		)
	}
	return registration, nil
}

// cloneToolRefs 复制工具引用切片，避免会话缓存被调用方修改。
func cloneToolRefs(refs []agentsession.ToolRef) []agentsession.ToolRef {
	if len(refs) == 0 {
		return nil
	}
	return append([]agentsession.ToolRef(nil), refs...)
}
