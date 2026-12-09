package runtime

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/domain"
)

// usageLLM 是每次响应都带真实输入用量的测试模型。
type usageLLM struct {
	// inputTokens 是每次请求上报的输入 token 数。
	inputTokens int
	// mu 保护 requests 的写入。
	mu sync.Mutex
	// requests 保存收到的请求。
	requests []domain.LLMRequest
}

// Generate 返回带用量的文本响应。
func (l *usageLLM) Generate(
	_ context.Context,
	request domain.LLMRequest,
) (domain.LLMResponse, error) {
	l.mu.Lock()
	l.requests = append(l.requests, request)
	l.mu.Unlock()
	response := textResponse("anchor answer")
	response.Usage = domain.LLMUsage{
		InputTokens:  l.inputTokens,
		OutputTokens: 7,
	}
	return response, nil
}

// Stream 返回错误，测试只走非流式路径。
func (l *usageLLM) Stream(
	context.Context,
	domain.LLMRequest,
	domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, context.Canceled
}

// TestTurnPersistsContextAnchor 验证轮次结束后把真实用量锚写回会话，
// 并且下一轮启动时又把它读回来。
func TestTurnPersistsContextAnchor(t *testing.T) {
	repository := &fakeSessionRepository{}
	messages := &fakeMessageRepository{}
	model := &usageLLM{inputTokens: 4321}
	manager := NewManagerWithRepositories(repository, messages, nil, nil, nil, nil)
	testAgent := newRuntimeTestAgent(t, model)
	if err := manager.RegisterAgent(AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
		NewAgent: func(*domain.ToolRegistry) (agent.Agent, error) {
			return testAgent, nil
		},
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	if _, err := manager.CreateSession(context.Background(), CreateSessionRequest{
		ID:        "anchor-session",
		AgentType: domain.AgentTypeMain,
	}); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	handle, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "anchor-session",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("hi")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := handle.Wait(ctx); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	repository.mu.Lock()
	anchor := repository.sessions["anchor-session"].ContextAnchor
	repository.mu.Unlock()
	if anchor.Tokens != model.inputTokens {
		t.Fatalf("anchor tokens = %d, want %d", anchor.Tokens, model.inputTokens)
	}
	if anchor.Sequence <= 0 {
		t.Fatalf("anchor sequence = %d, want the covered message sequence", anchor.Sequence)
	}
	if anchor.Envelope == "" {
		t.Fatal("anchor envelope is empty")
	}

	model.mu.Lock()
	request := model.requests[0]
	model.mu.Unlock()
	if request.ContextAnchor.Valid() {
		t.Fatalf("first request used anchor %+v, want none", request.ContextAnchor)
	}

	second, err := manager.StartTurn(context.Background(), StartTurnRequest{
		SessionID: "anchor-session",
		Input: domain.TurnInput{
			Messages: []domain.Message{userMessage("again")},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn() error = %v", err)
	}
	if _, err := second.Wait(ctx); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	model.mu.Lock()
	secondRequest := model.requests[1]
	model.mu.Unlock()
	if secondRequest.ContextAnchor.Tokens != model.inputTokens {
		t.Fatalf(
			"second request anchor = %+v, want the persisted anchor",
			secondRequest.ContextAnchor,
		)
	}
}
