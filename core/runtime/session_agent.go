package runtime

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/jiawei666/egent/core/agent"
	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// sessionToolRefs 返回指定 Agent 类型当前注册工具目录的快照。
func (m *Manager) sessionToolRefs(
	agentType domain.AgentType,
) ([]domain.ToolRef, error) {
	m.mu.RLock()
	registration, exists := m.agents[agentType]
	m.mu.RUnlock()
	if !exists {
		return nil, fmt.Errorf(
			"%w: %s",
			apperrors.ErrRuntimeAgentNotFound,
			agentType,
		)
	}
	if registration.Tools == nil {
		return nil, nil
	}
	return registration.Tools.Refs(), nil
}

// buildSessionToolRegistry 按持久化顺序从当前工具目录恢复会话工具。
//
// 目录中不存在的工具会被跳过并记录告警，剩余工具保持原顺序。
func buildSessionToolRegistry(
	catalog *domain.ToolRegistry,
	refs []domain.ToolRef,
) (*domain.ToolRegistry, error) {
	tools := make([]domain.Tool, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if ref.Kind != "" && ref.Kind != domain.ToolKindFunction {
			slog.Warn(
				"session tool kind is not supported",
				"tool", ref.Name,
				"kind", ref.Kind,
			)
			continue
		}
		if _, exists := seen[ref.Name]; exists {
			slog.Warn("session tool ref is duplicated", "tool", ref.Name)
			continue
		}
		tool, exists := catalog.Lookup(ref.Name)
		if !exists {
			slog.Warn("session tool is not available", "tool", ref.Name)
			continue
		}
		seen[ref.Name] = struct{}{}
		tools = append(tools, tool)
	}
	registry, err := domain.NewToolRegistry(tools...)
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
	registration AgentRegistration,
	refs []domain.ToolRef,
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

// prepareSessionAgent 解析会话绑定的 Agent 类型并构建本轮执行实例。
func (m *Manager) prepareSessionAgent(
	sessionID string,
) (domain.AgentType, agent.Agent, error) {
	m.mu.RLock()
	runtimeSession := m.sessions[sessionID]
	var sessionToolRefs []domain.ToolRef
	if runtimeSession != nil {
		sessionToolRefs = cloneToolRefs(runtimeSession.toolRefs)
	}
	m.mu.RUnlock()

	agentType, err := m.sessionAgentType(sessionID)
	if err != nil {
		return "", nil, err
	}
	registration, err := m.agentRegistration(agentType)
	if err != nil {
		return "", nil, err
	}
	sessionAgent, err := newSessionAgent(registration, sessionToolRefs)
	if err != nil {
		return "", nil, err
	}
	return agentType, sessionAgent, nil
}

// sessionAgentType 返回会话绑定的 Agent 类型，不做任何实例构建。
func (m *Manager) sessionAgentType(
	sessionID string,
) (domain.AgentType, error) {
	m.mu.RLock()
	runtimeSession := m.sessions[sessionID]
	sessionAgentType := domain.AgentType("")
	if runtimeSession != nil {
		sessionAgentType = runtimeSession.agentType
	}
	m.mu.RUnlock()

	agentType := domain.AgentType(strings.TrimSpace(string(sessionAgentType)))
	if agentType == "" {
		return "", fmt.Errorf(
			"runtime: session %s has no agent type binding",
			sessionID,
		)
	}
	return agentType, nil
}

// agentRegistration 返回指定 Agent 类型的注册项。
func (m *Manager) agentRegistration(
	agentType domain.AgentType,
) (AgentRegistration, error) {
	m.mu.RLock()
	registration, exists := m.agents[agentType]
	m.mu.RUnlock()
	if !exists {
		return AgentRegistration{}, fmt.Errorf(
			"%w: %s",
			apperrors.ErrRuntimeAgentNotFound,
			agentType,
		)
	}
	return registration, nil
}

// cloneToolRefs 复制工具引用切片，避免会话缓存被调用方修改。
func cloneToolRefs(refs []domain.ToolRef) []domain.ToolRef {
	if len(refs) == 0 {
		return nil
	}
	return append([]domain.ToolRef(nil), refs...)
}
