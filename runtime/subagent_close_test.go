package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// TestCloseSubagentRefusesRunningChild 验证默认拒绝关闭仍在运行的子代理：
// 子轮次还在跑时直接关闭会丢掉它还没有用 send_message 发出的最终报告。
func TestCloseSubagentRefusesRunningChild(t *testing.T) {
	t.Parallel()

	manager := NewManagerWithRepositories(&fakeSessionRepository{}, nil, nil, nil, nil, nil)
	parentModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "parent done",
	}
	childModel := &blockingLLM{
		started: make(chan struct{}),
		release: make(chan struct{}),
		answer:  "child done",
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newRuntimeTestAgent(t, parentModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(main) error = %v", err)
	}
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeSub,
		Agent: newRuntimeTestAgent(t, childModel),
	}); err != nil {
		t.Fatalf("RegisterAgent(sub) error = %v", err)
	}
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)

	parentHandle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "parent",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("parent task")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn(parent) error = %v", err)
	}
	select {
	case <-parentModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("parent model did not start")
	}
	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentHandle.Info().TurnID, SessionID: "parent"},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	select {
	case <-childModel.started:
	case <-time.After(2 * time.Second):
		t.Fatal("child model did not start")
	}

	sender := domain.ToolExecutionContext{
		TurnID:    parentHandle.Info().TurnID,
		SessionID: "parent",
	}
	results, err := manager.CloseSubagent(
		context.Background(),
		sender,
		childHandle.Info().TurnID,
		false,
	)
	if err != nil {
		t.Fatalf("CloseSubagent(running) error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("CloseSubagent(running) results = %#v, want one result", results)
	}
	if results[0].Closed {
		t.Fatal("running child must not be closed without force")
	}
	if !strings.Contains(results[0].Error, "still running") {
		t.Fatalf(
			"CloseSubagent(running) error text = %q, want a still-running reason",
			results[0].Error,
		)
	}
	if results[0].Status != TurnRunning {
		t.Fatalf("CloseSubagent(running) status = %q, want %q", results[0].Status, TurnRunning)
	}
	if childHandle.Status() != TurnRunning {
		t.Fatalf("child status = %q, want it still running", childHandle.Status())
	}
	entries, err := manager.SessionTree(context.Background(), "parent")
	if err != nil {
		t.Fatalf("SessionTree() error = %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("SessionTree() = %#v, want parent and the running child", entries)
	}

	// 收尾：force 关闭仍在运行的子代理，取消子轮次后结束父轮次。
	results, err = manager.CloseSubagent(
		context.Background(),
		sender,
		childHandle.Info().TurnID,
		true,
	)
	if err != nil {
		t.Fatalf("CloseSubagent(force) error = %v", err)
	}
	if len(results) != 1 || !results[0].Closed {
		t.Fatalf("CloseSubagent(force) results = %#v, want one closed child", results)
	}
	if _, err := childHandle.Wait(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("child Wait() error = %v, want context.Canceled", err)
	}
	close(parentModel.release)
	if _, err := parentHandle.Wait(context.Background()); err != nil {
		t.Fatalf("parent Wait() error = %v", err)
	}
}

// TestCloseSubagentBySessionIDAfterRestart 验证重启后按子会话标识仍能回收子代理。
//
// 进程重启后子轮次句柄已经不在内存，只按轮次标识关闭会让模型永远关不掉
// 重启前创建的子会话。
func TestCloseSubagentBySessionIDAfterRestart(t *testing.T) {
	sessions, messages := newSubagentPersistenceStores(t)
	first := newRegisteredSubagentManager(t, sessions, messages)
	parentTurnID, childSessionID := createSubagentTestSessions(t, first, messages)

	// 用同一组仓储重建 Runtime，等价于重启进程：turnHandles 为空。
	restarted := newRegisteredSubagentManager(t, sessions, messages)
	results, err := restarted.CloseSubagent(
		context.Background(),
		domain.ToolExecutionContext{
			TurnID:    parentTurnID,
			SessionID: "detached-parent",
		},
		childSessionID,
		false,
	)
	if err != nil {
		t.Fatalf("CloseSubagent(session id) error = %v", err)
	}
	if len(results) != 1 || !results[0].Closed {
		t.Fatalf("CloseSubagent(session id) results = %#v, want one closed child", results)
	}
	if results[0].SessionID != childSessionID {
		t.Fatalf(
			"CloseSubagent(session id) session = %q, want %q",
			results[0].SessionID,
			childSessionID,
		)
	}

	stored, err := sessions.Get(context.Background(), childSessionID)
	if err != nil {
		t.Fatalf("Get(child) error = %v", err)
	}
	if stored.ClosedAt.IsZero() {
		t.Fatal("child session closed_at is empty after close")
	}
	entries, err := restarted.SessionTree(context.Background(), "detached-parent")
	if err != nil {
		t.Fatalf("SessionTree() error = %v", err)
	}
	if len(entries) != 1 || entries[0].Session.ID != "detached-parent" {
		t.Fatalf("SessionTree() = %#v, want only the parent session", entries)
	}
}

// TestCloseSubagentsAllClosesOpenChildren 验证 target 为 all 时逐个关闭会话下的
// 全部子代理，没有子代理时返回空结果而不是报错。
func TestCloseSubagentsAllClosesOpenChildren(t *testing.T) {
	t.Parallel()

	manager := NewManagerWithRepositories(&fakeSessionRepository{}, nil, nil, nil, nil, nil)
	registerFakeAgentPair(t, manager)
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)
	for _, childSessionID := range []string{"child-a", "child-b"} {
		if _, err := manager.CreateSession(context.Background(), CreateSessionRequest{
			ID:              childSessionID,
			ParentSessionID: "parent",
			AgentType:       domain.AgentTypeSub,
		}); err != nil {
			t.Fatalf("CreateSession(%s) error = %v", childSessionID, err)
		}
	}

	sender := domain.ToolExecutionContext{SessionID: "parent"}
	results, err := manager.CloseSubagent(context.Background(), sender, "all", false)
	if err != nil {
		t.Fatalf("CloseSubagent(all) error = %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("CloseSubagent(all) results = %#v, want two results", results)
	}
	for _, result := range results {
		if !result.Closed {
			t.Fatalf("CloseSubagent(all) result = %#v, want it closed", result)
		}
	}
	entries, err := manager.SessionTree(context.Background(), "parent")
	if err != nil {
		t.Fatalf("SessionTree() error = %v", err)
	}
	if len(entries) != 1 || entries[0].Session.ID != "parent" {
		t.Fatalf("SessionTree() = %#v, want only the parent session", entries)
	}

	results, err = manager.CloseSubagent(context.Background(), sender, "all", false)
	if err != nil {
		t.Fatalf("CloseSubagent(all) with no children error = %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("CloseSubagent(all) with no children = %#v, want no results", results)
	}
}

// TestCloseSubagentRejectsForeignSession 验证调用方只能关闭自己派生的子会话，
// 也不能把自己的会话当成子代理关闭。
func TestCloseSubagentRejectsForeignSession(t *testing.T) {
	t.Parallel()

	manager := NewManagerWithRepositories(&fakeSessionRepository{}, nil, nil, nil, nil, nil)
	registerFakeAgentPair(t, manager)
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)
	createRuntimeTestSession(t, manager, "other-parent", domain.AgentTypeMain)
	if _, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:              "other-child",
		ParentSessionID: "other-parent",
		AgentType:       domain.AgentTypeSub,
	}); err != nil {
		t.Fatalf("CreateSession(other-child) error = %v", err)
	}

	sender := domain.ToolExecutionContext{SessionID: "parent"}
	for _, target := range []string{"other-child", "parent"} {
		if _, err := manager.CloseSubagent(
			context.Background(),
			sender,
			target,
			false,
		); !errors.Is(err, apperrors.ErrRuntimeSubagentUnauthorized) {
			t.Fatalf(
				"CloseSubagent(%s) error = %v, want ErrRuntimeSubagentUnauthorized",
				target,
				err,
			)
		}
	}
	stored, err := manager.sessionRepo.Get(context.Background(), "other-child")
	if err != nil {
		t.Fatalf("Get(other-child) error = %v", err)
	}
	if !stored.ClosedAt.IsZero() {
		t.Fatal("foreign child session must stay open")
	}
}

// TestListSubagentsReportsOpenChildren 验证列表工具只返回调用方派生的子代理会话，
// 带上最近轮次状态，并在关闭后变空。
func TestListSubagentsReportsOpenChildren(t *testing.T) {
	t.Parallel()

	manager := NewManagerWithRepositories(&fakeSessionRepository{}, nil, nil, nil, nil, nil)
	registerFakeAgentPair(t, manager)
	createRuntimeTestSession(t, manager, "parent", domain.AgentTypeMain)
	parentTurnID := runSubagentTestTurn(t, manager, "parent", "parent-input", "parent task")

	childHandle, err := manager.StartSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentTurnID, SessionID: "parent"},
		SubagentToolConfig{AgentType: domain.AgentTypeSub},
		"child task",
	)
	if err != nil {
		t.Fatalf("StartSubagent() error = %v", err)
	}
	if _, err := childHandle.Wait(context.Background()); err != nil {
		t.Fatalf("child Wait() error = %v", err)
	}

	subagents, err := manager.ListSubagents(context.Background(), "parent")
	if err != nil {
		t.Fatalf("ListSubagents() error = %v", err)
	}
	if len(subagents) != 1 {
		t.Fatalf("ListSubagents() = %#v, want one child", subagents)
	}
	child := subagents[0]
	if child.SessionID != childHandle.Info().SessionID {
		t.Fatalf("child session = %q, want %q", child.SessionID, childHandle.Info().SessionID)
	}
	if child.TurnID != childHandle.Info().TurnID {
		t.Fatalf("child turn = %q, want %q", child.TurnID, childHandle.Info().TurnID)
	}
	if child.Status != TurnCompleted {
		t.Fatalf("child status = %q, want %q", child.Status, TurnCompleted)
	}
	if !strings.HasPrefix(child.Title, "sub_") {
		t.Fatalf("child title = %q, want a sub_ prefix", child.Title)
	}

	tool := NewListSubagentsTool(manager)
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentTurnID, SessionID: "parent"},
		nil,
	)
	if result.IsError {
		t.Fatalf("list_subagents tool error = %q", result.Content)
	}
	if !strings.Contains(result.Content, childHandle.Info().SessionID) {
		t.Fatalf("list_subagents output = %q, want the child session id", result.Content)
	}

	if _, err := manager.CloseSubagent(
		context.Background(),
		domain.ToolExecutionContext{TurnID: parentTurnID, SessionID: "parent"},
		"all",
		false,
	); err != nil {
		t.Fatalf("CloseSubagent(all) error = %v", err)
	}
	subagents, err = manager.ListSubagents(context.Background(), "parent")
	if err != nil {
		t.Fatalf("ListSubagents() after close error = %v", err)
	}
	if len(subagents) != 0 {
		t.Fatalf("ListSubagents() after close = %#v, want no children", subagents)
	}
}

// registerFakeAgentPair 注册使用固定文本模型的 main 与 sub 两类 Agent。
//
// 创建会话要求 Agent 类型已注册；关闭与列表测试不需要真实模型响应，
// 因此共用 fakeLLM。
func registerFakeAgentPair(t *testing.T, manager *Manager) {
	t.Helper()
	for _, agentType := range []domain.AgentType{
		domain.AgentTypeMain,
		domain.AgentTypeSub,
	} {
		if err := manager.RegisterAgent(AgentRegistration{
			Type:  agentType,
			Agent: newRuntimeTestAgent(t, fakeLLM{}),
		}); err != nil {
			t.Fatalf("RegisterAgent(%s) error = %v", agentType, err)
		}
	}
}
