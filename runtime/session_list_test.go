package runtime

import (
	"context"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// newSessionListTestManager 创建注册了主 Agent 且带内存仓储的 Runtime。
func newSessionListTestManager(t *testing.T) (*Manager, *fakeSessionRepository) {
	t.Helper()
	repository := &fakeSessionRepository{}
	manager := NewManagerWithRepositories(repository, nil, nil)
	tools := newSessionTestRegistry(t, "read")
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: newSessionTestAgent(t, newSessionHistoryLLM(), tools),
		Tools: tools,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	return manager, repository
}

// TestCreateSessionStoresWorkingDir 验证创建会话时保存工作目录快照。
func TestCreateSessionStoresWorkingDir(t *testing.T) {
	manager, repository := newSessionListTestManager(t)
	created, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:         "session-dir",
		Title:      "dir",
		AgentType:  domain.AgentTypeMain,
		WorkingDir: "  /work/alpha  ",
	})
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	if created.WorkingDir != "/work/alpha" {
		t.Fatalf("created working dir = %q, want /work/alpha", created.WorkingDir)
	}

	stored, err := repository.Get(context.Background(), "session-dir")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.WorkingDir != "/work/alpha" {
		t.Fatalf("stored working dir = %q, want /work/alpha", stored.WorkingDir)
	}
}

// TestSessionWorkingDirectoryFollowsSession 验证轮次使用会话记录的工作目录。
func TestSessionWorkingDirectoryFollowsSession(t *testing.T) {
	manager, repository := newSessionListTestManager(t)
	repository.sessions = map[string]domain.Session{
		"session-dir": {
			ID:         "session-dir",
			AgentType:  domain.AgentTypeMain,
			WorkingDir: "/work/alpha",
		},
	}
	if err := manager.requireSession(context.Background(), "session-dir"); err != nil {
		t.Fatalf("requireSession() error = %v", err)
	}
	if got := manager.sessionWorkingDirectory("session-dir"); got != "/work/alpha" {
		t.Fatalf("working dir = %q, want /work/alpha", got)
	}

	// 没有持久化记录的会话回退为空，由工具使用默认根目录。
	if got := manager.sessionWorkingDirectory("missing"); got != "" {
		t.Fatalf("working dir for unknown session = %q, want empty", got)
	}
}
