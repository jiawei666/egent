package tui

import (
	"context"
	"fmt"
	"testing"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// tuiTestAgent 是只用于创建会话绑定的测试 Agent。
type tuiTestAgent struct{}

// Description 返回测试 Agent 描述。
func (tuiTestAgent) Description() string {
	return "tui test agent"
}

// Turn 拒绝执行；这些测试不会启动真实轮次。
func (tuiTestAgent) Turn(
	context.Context,
	domain.TurnInput,
) (*agent.EventStream, error) {
	return nil, fmt.Errorf("tui test agent turn should not be called")
}

// Compact 返回空检查点；这些测试不会触发真实压缩。
func (tuiTestAgent) Compact(
	context.Context,
	string,
	[]domain.Message,
) (*domain.ContextCompaction, error) {
	return nil, nil
}

// newTUITestManager 创建已注册主 Agent 的 Runtime。
func newTUITestManager(t *testing.T) *runtime.Manager {
	t.Helper()
	manager := runtime.NewManager()
	if err := manager.RegisterAgent(runtime.AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: tuiTestAgent{},
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	return manager
}
