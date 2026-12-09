package agent

import (
	"context"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// turnContextRecorder 记录本轮传入中间件的 TurnContext。
type turnContextRecorder struct {
	// BaseMiddleware 提供未覆盖钩子的空实现。
	BaseMiddleware
	// captured 是第一次步骤开始时看到的轮次上下文。
	captured *TurnContext
}

// WrapStep 记录轮次上下文后执行下层步骤。
func (r *turnContextRecorder) WrapStep(next StepFunc) StepFunc {
	return func(
		ctx context.Context,
		turnContext *TurnContext,
		stepIndex int,
	) (StepResult, error) {
		if r.captured == nil {
			r.captured = turnContext
		}
		return next(ctx, turnContext, stepIndex)
	}
}

// newAuthorityTestAgent 创建一个只回复一句正文的测试 Agent。
func newAuthorityTestAgent(t *testing.T, recorder *turnContextRecorder) *ReActAgent {
	t.Helper()
	model := &fakeLLM{
		stream: func(
			context.Context,
			domain.LLMRequest,
			domain.LLMStreamHandler,
		) (domain.LLMResponse, error) {
			return domain.LLMResponse{
				Message: domain.Message{
					ID:    "assistant-1",
					Role:  domain.RoleAssistant,
					Parts: []domain.ContentPart{domain.TextPart{Text: "done"}},
				},
				StopReason: domain.LLMStopReasonEndTurn,
			}, nil
		},
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          model,
		ContextManager: newTestContextManager(t),
		Middlewares:    []Middleware{recorder},
		Streaming:      true,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	return reActAgent
}

// TestTurnContextReportsDirectHumanInput 验证只有人类来源的新增输入才算授权。
func TestTurnContextReportsDirectHumanInput(t *testing.T) {
	cases := []struct {
		// name 是子测试名称。
		name string
		// newMessages 是本轮新增输入。
		newMessages []domain.Message
		// want 是期望的 DirectHuman。
		want bool
	}{
		{
			name: "human turn",
			newMessages: []domain.Message{{
				Role:   domain.RoleUser,
				Source: domain.MessageSource{Kind: domain.MessageSourceUser},
			}},
			want: true,
		},
		{
			name: "goal turn",
			newMessages: []domain.Message{{
				Role:   domain.RoleUser,
				Source: domain.MessageSource{Kind: domain.MessageSourceGoal},
			}},
			want: false,
		},
		{
			name: "subagent message",
			newMessages: []domain.Message{{
				Role:   domain.RoleUser,
				Source: domain.MessageSource{Kind: domain.MessageSourceSubagent},
			}},
			want: false,
		},
		{
			name:        "no new messages",
			newMessages: nil,
			want:        false,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := &turnContextRecorder{}
			reActAgent := newAuthorityTestAgent(t, recorder)
			stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
				TurnID:      "turn-1",
				SessionID:   "session-1",
				Messages:    []domain.Message{{Role: domain.RoleUser}},
				NewMessages: testCase.newMessages,
			})
			if err != nil {
				t.Fatalf("Turn() error = %v", err)
			}
			if _, err := stream.Collect(context.Background()); err != nil {
				t.Fatalf("Collect() error = %v", err)
			}
			if recorder.captured == nil {
				t.Fatal("middleware never saw a turn context")
			}
			if recorder.captured.DirectHuman != testCase.want {
				t.Fatalf(
					"DirectHuman = %v, want %v",
					recorder.captured.DirectHuman,
					testCase.want,
				)
			}
		})
	}
}
