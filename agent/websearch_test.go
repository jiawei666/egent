package agent

import (
	"context"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestReActAgentForwardsWebSearch 验证联网搜索开关进入模型请求。
func TestReActAgentForwardsWebSearch(t *testing.T) {
	t.Parallel()

	var captured domain.LLMRequest
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			captured = request
			return textResponse("done"), nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Name:           "writer",
		Model:          model,
		ContextManager: newTestContextManager(t),
		WebSearch:      true,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-web-search",
		Messages: []domain.Message{userMessage("hello")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if !captured.WebSearch {
		t.Fatal("WebSearch = false, want true in model request")
	}
}
