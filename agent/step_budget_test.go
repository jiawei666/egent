package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestStepBudgetNoticeEscalates 验证步数提醒按阈值分级，未命中阈值时保持静默。
func TestStepBudgetNoticeEscalates(t *testing.T) {
	t.Parallel()

	budget, err := newStepBudget([]int{3, 5, 8})
	if err != nil {
		t.Fatalf("newStepBudget() error = %v", err)
	}
	cases := []struct {
		// name 是用例名称。
		name string
		// step 是待检查的步骤序号。
		step int
		// contains 是提醒正文必须包含的片段。
		contains []string
		// silent 表示该步骤不应产生提醒。
		silent bool
	}{
		{name: "非阈值步骤", step: 2, silent: true},
		{name: "首阈值", step: 3, contains: []string{"has used 3 steps"}},
		{
			name:     "中间阈值带剩余步数",
			step:     5,
			contains: []string{"5 of 8 steps", "3 left"},
		},
		{
			name:     "末阈值禁用工具",
			step:     8,
			contains: []string{"last step", "ends at 8", "tools are now disabled"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			notice := budget.notice(testCase.step)
			if testCase.silent {
				if notice != "" {
					t.Fatalf("notice = %q, want empty", notice)
				}
				return
			}
			for _, fragment := range testCase.contains {
				if !strings.Contains(notice, fragment) {
					t.Fatalf("notice = %q, want fragment %q", notice, fragment)
				}
			}
		})
	}
}

// TestStepBudgetRejectsInvalidThresholds 验证非法阈值列表在构造时直接报错。
func TestStepBudgetRejectsInvalidThresholds(t *testing.T) {
	t.Parallel()

	cases := map[string][]int{
		"空列表":   nil,
		"小于 2":  {1, 5},
		"重复阈值":  {5, 5},
		"未严格递增": {5, 3},
	}
	for name, warnings := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := newStepBudget(warnings); err == nil {
				t.Fatalf("newStepBudget(%v) error = nil, want error", warnings)
			}
		})
	}
}

// TestReActTurnInjectsStepBudgetNotice 验证命中阈值时注入提醒并在硬停步禁用工具。
func TestReActTurnInjectsStepBudgetNotice(t *testing.T) {
	t.Parallel()

	var (
		// requestedTools 记录每次模型请求携带的工具数量。
		requestedTools []int
		// step 是当前模型调用序号。
		step int
	)
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			requestedTools = append(requestedTools, len(request.Tools))
			step++
			switch step {
			case 1, 2:
				return domain.LLMResponse{
					Message: domain.Message{
						ID:   "assistant-tool",
						Role: domain.RoleAssistant,
						Parts: []domain.ContentPart{
							domain.ToolCallPart{
								CallID:    fmt.Sprintf("call-%d", step),
								Name:      "echo",
								Arguments: json.RawMessage(`{"value":"hi"}`),
							},
						},
					},
					StopReason: domain.LLMStopReasonToolCalls,
				}, nil
			default:
				// 硬停步骤必须只收到收尾提醒，并且已经没有任何工具。
				lastMessage := request.Messages[len(request.Messages)-1]
				if !strings.Contains(messageText(lastMessage), "last step") {
					t.Fatalf("final step last message = %q", messageText(lastMessage))
				}
				if lastMessage.Source.Kind != domain.MessageSourceAgent {
					t.Fatalf(
						"final notice source = %q, want %q",
						lastMessage.Source.Kind,
						domain.MessageSourceAgent,
					)
				}
				return textResponse("summary of completed work"), nil
			}
		},
	}
	tools, err := domain.NewToolRegistry(echoTool{})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	messages := &captureMessageStore{}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:              model,
		ContextManager:     newTestContextManager(t),
		Tools:              tools,
		MessageRepository:  messages,
		StepBudgetWarnings: []int{2, 3},
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-step-budget",
		Messages: []domain.Message{userMessage("do work")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if messageText(result.Message) != "summary of completed work" {
		t.Fatalf("result text = %q", messageText(result.Message))
	}
	if len(requestedTools) != 3 {
		t.Fatalf("model calls = %d, want 3", len(requestedTools))
	}
	if requestedTools[0] == 0 || requestedTools[2] != 0 {
		t.Fatalf("requested tools = %v, want tools on early steps and none at hard stop", requestedTools)
	}

	var notices int
	for _, message := range messages.messages {
		if message.Source.Kind != domain.MessageSourceAgent {
			continue
		}
		notices++
		if !strings.HasPrefix(messageText(message), "Runtime notice:") {
			t.Fatalf("notice text = %q", messageText(message))
		}
	}
	if notices != 2 {
		t.Fatalf("persisted notices = %d, want 2", notices)
	}
}

// TestReActTurnStopsAtHardStop 验证模型在硬停步骤仍请求工具时以预算耗尽结束。
func TestReActTurnStopsAtHardStop(t *testing.T) {
	t.Parallel()

	model := &fakeLLM{
		generate: func(
			_ context.Context,
			_ domain.LLMRequest,
		) (domain.LLMResponse, error) {
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   "assistant-tool",
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						domain.ToolCallPart{
							CallID:    "call-loop",
							Name:      "echo",
							Arguments: json.RawMessage(`{"value":"loop"}`),
						},
					},
				},
				StopReason: domain.LLMStopReasonToolCalls,
			}, nil
		},
	}
	tools, err := domain.NewToolRegistry(echoTool{})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:              model,
		ContextManager:     newTestContextManager(t),
		Tools:              tools,
		StepBudgetWarnings: []int{2},
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-step-budget-exhausted",
		Messages: []domain.Message{userMessage("loop forever")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	if _, err := stream.Wait(context.Background()); err == nil {
		t.Fatal("Wait() error = nil, want step budget exhausted error")
	} else if !strings.Contains(err.Error(), "step budget exhausted") {
		t.Fatalf("Wait() error = %v", err)
	}
}

// TestReActAgentDefaultStepBudgetWarnings 验证未配置阈值时使用内置序列。
func TestReActAgentDefaultStepBudgetWarnings(t *testing.T) {
	t.Parallel()

	reActAgent, err := NewReActAgent(ReActConfig{
		Model:          &fakeLLM{},
		ContextManager: newTestContextManager(t),
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	budget := stepBudget{warnings: reActAgent.config.StepBudgetWarnings}
	if budget.hardStop() != 1024 {
		t.Fatalf("hard stop = %d, want 1024", budget.hardStop())
	}
	if budget.warnings[0] != 100 {
		t.Fatalf("first warning = %d, want 100", budget.warnings[0])
	}
}

// TestReActTurnFinalStepKeepsTextWithoutTools 验证硬停步骤返回正文和工具调用时
// 只采用正文，工具调用不被执行。
func TestReActTurnFinalStepKeepsTextWithoutTools(t *testing.T) {
	t.Parallel()

	var (
		// step 是当前模型调用序号。
		step int
		// executions 记录工具被执行的总次数。
		executions int
	)
	model := &fakeLLM{
		generate: func(
			_ context.Context,
			request domain.LLMRequest,
		) (domain.LLMResponse, error) {
			step++
			if step == 2 && len(request.Tools) != 0 {
				t.Fatalf("final step tools = %d, want 0", len(request.Tools))
			}
			return domain.LLMResponse{
				Message: domain.Message{
					ID:   "assistant-final",
					Role: domain.RoleAssistant,
					Parts: []domain.ContentPart{
						domain.TextPart{Text: "completed what I could"},
						domain.ToolCallPart{
							CallID:    "call-ignored",
							Name:      "observe",
							Arguments: json.RawMessage(`{}`),
						},
					},
				},
				StopReason: domain.LLMStopReasonToolCalls,
			}, nil
		},
	}
	tools, err := domain.NewToolRegistry(observingTool{executions: &executions})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	reActAgent, err := NewReActAgent(ReActConfig{
		Model:              model,
		ContextManager:     newTestContextManager(t),
		Tools:              tools,
		StepBudgetWarnings: []int{2},
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}

	stream, err := reActAgent.Turn(context.Background(), domain.TurnInput{
		TurnID:   "turn-step-budget-final-text",
		Messages: []domain.Message{userMessage("finish up")},
	})
	if err != nil {
		t.Fatalf("Turn() error = %v", err)
	}
	result, err := stream.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if messageText(result.Message) != "completed what I could" {
		t.Fatalf("result text = %q", messageText(result.Message))
	}
	if executions != 1 {
		t.Fatalf("tool executions = %d, want only the pre-limit step", executions)
	}
}

// observingTool 是只记录执行次数的测试工具。
type observingTool struct {
	// executions 指向共享的执行次数。
	executions *int
}

// Definition 返回观测工具的模型定义。
func (observingTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "observe",
		Description: "Record that the tool ran.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
	}
}

// Execute 记录执行并返回固定结果。
func (t observingTool) Execute(
	_ context.Context,
	_ domain.ToolExecutionContext,
	_ json.RawMessage,
) domain.ToolResult {
	*t.executions++
	return domain.ToolResult{Content: "ran"}
}

// IsConcurrencySafe 报告观测工具不可并发调用。
func (observingTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return false
}

// TestStepBudgetWarningsByRoundKind 验证普通轮次和 goal 轮次使用不同阈值。
func TestStepBudgetWarningsByRoundKind(t *testing.T) {
	reActAgent := &ReActAgent{config: ReActConfig{
		StepBudgetWarnings: []int{10, 20},
	}}
	if got := reActAgent.stepBudgetWarnings(&TurnContext{}); len(got) != 2 ||
		got[0] != 10 || got[1] != 20 {
		t.Fatalf("normal warnings = %v, want configured thresholds", got)
	}
	got := reActAgent.stepBudgetWarnings(&TurnContext{GoalTurn: 3})
	if len(got) != 2 || got[0] != 300 || got[1] != 400 {
		t.Fatalf("goal warnings = %v, want goal thresholds", got)
	}
	if goalStepBudgetWarnings()[1] >= defaultStepBudgetWarnings()[4] {
		t.Fatal("goal hard stop must be earlier than the normal one")
	}
}

// TestStepBudgetGoalNotices 验证 goal 轮次的提醒不说"结束任务"。
func TestStepBudgetGoalNotices(t *testing.T) {
	budget := stepBudget{warnings: goalStepBudgetWarnings(), goal: true}
	progress := budget.notice(300)
	for _, want := range []string{"goal turn", "next concrete action"} {
		if !strings.Contains(progress, want) {
			t.Fatalf("progress notice = %q, want %q", progress, want)
		}
	}
	final := budget.notice(400)
	for _, want := range []string{
		"last step of this goal turn",
		"next turn continues automatically",
	} {
		if !strings.Contains(final, want) {
			t.Fatalf("final notice = %q, want %q", final, want)
		}
	}
	if strings.Contains(final, "final response") {
		t.Fatalf("goal turn notice must not ask for a final response: %q", final)
	}
}
