package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jiawei666/egent/application/model"
	"github.com/jiawei666/egent/application/tool"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convhistory "github.com/jiawei666/egent/domain/conversation/history"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

type scriptedModel struct{ requests []agentmodel.LLMRequest }

func (m *scriptedModel) Generate(_ context.Context, request agentmodel.LLMRequest) (model.LLMResponse, error) {
	m.requests = append(m.requests, request)
	var part convmessage.ContentPart = convmessage.TextPart{Text: "完成"}
	reason := agentmodel.LLMStopReasonEndTurn
	if len(m.requests) == 1 {
		part = convmessage.ToolCallPart{CallID: "id", Name: "read"}
		reason = agentmodel.LLMStopReasonToolCalls
	}
	return model.LLMResponse{StopReason: reason, Message: convmessage.Message{Role: convmessage.RoleAssistant, Parts: []convmessage.ContentPart{part}}}, nil
}
func (*scriptedModel) Stream(context.Context, agentmodel.LLMRequest, model.LLMStreamHandler) (model.LLMResponse, error) {
	panic("意外的流式请求")
}

type longOutput struct{}

func (longOutput) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{Name: "read"}
}
func (longOutput) IsConcurrencySafe(json.RawMessage) bool { return false }
func (longOutput) Execute(context.Context, tool.ToolExecutionContext, json.RawMessage) agenttool.ToolResult {
	return agenttool.ToolResult{Content: strings.Repeat("x", 4096)}
}

type history struct{ messages []convmessage.Message }

func (h *history) Append(_ context.Context, msgs []convmessage.Message) ([]convmessage.Message, error) {
	for i := range msgs {
		msgs[i].Sequence = int64(len(h.messages) + 1)
		h.messages = append(h.messages, msgs[i])
	}
	return msgs, nil
}

func (h *history) List(context.Context, string) ([]convmessage.Message, error) {
	return h.messages, nil
}

func Test工具结果完整入库且硬停步只收到裁剪副本(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	contexts, err := modelcontext.NewManager(modelcontext.Config{Model: modelcontext.ModelLimits{ContextWindow: 64000, MaxOutputTokens: 2048}, ToolResultMaxBytes: 512})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := tool.NewToolRegistry(longOutput{})
	if err != nil {
		t.Fatal(err)
	}
	m, h := &scriptedModel{}, &history{}
	a, err := NewReActAgent(ReActConfig{Model: m, ContextManager: contexts, Tools: tools, Messages: convhistory.NewMessages(h), StepBudgetWarnings: []int{2}})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := a.Turn(ctx, agentturn.TurnInput{SessionID: "s", TurnID: "t", Messages: []convmessage.Message{{Role: convmessage.RoleUser, Parts: []convmessage.ContentPart{convmessage.TextPart{Text: "读取"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.requests) != 2 || len(m.requests[0].Tools) != 1 || len(m.requests[1].Tools) != 0 {
		t.Fatalf("请求或工具数量不符：%+v", m.requests)
	}
	result := func(messages []convmessage.Message) string {
		t.Helper()
		for _, msg := range messages {
			for _, part := range msg.Parts {
				if p, ok := part.(convmessage.ToolResultPart); ok && p.CallID == "id" {
					return p.Content
				}
			}
		}
		t.Fatal("没有关联的工具结果")
		return ""
	}
	if len(result(h.messages)) != 4096 || len(result(m.requests[1].Messages)) >= 4096 {
		t.Fatal("原始消息与可见历史未正确分离")
	}
}

// truncatedModel 每次都返回带工具请求的截断响应。
type truncatedModel struct{ scriptedModel }

func (m *truncatedModel) Generate(_ context.Context, request agentmodel.LLMRequest) (model.LLMResponse, error) {
	m.requests = append(m.requests, request)
	return model.LLMResponse{StopReason: agentmodel.LLMStopReasonMaxTokens, Message: convmessage.Message{Role: convmessage.RoleAssistant, Parts: []convmessage.ContentPart{convmessage.ToolCallPart{CallID: "id", Name: "read"}}}}, nil
}

func Test截断跳过工具且硬停不追加纠错(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	contexts, err := modelcontext.NewManager(modelcontext.Config{Model: modelcontext.ModelLimits{ContextWindow: 64000, MaxOutputTokens: 2048}})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := tool.NewToolRegistry(longOutput{})
	if err != nil {
		t.Fatal(err)
	}
	m, h := &truncatedModel{}, &history{}
	a, err := NewReActAgent(ReActConfig{Model: m, ContextManager: contexts, Tools: tools, Messages: convhistory.NewMessages(h), StepBudgetWarnings: []int{2}})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := a.Turn(ctx, agentturn.TurnInput{SessionID: "s", TurnID: "t", Messages: []convmessage.Message{{Role: convmessage.RoleUser, Parts: []convmessage.ContentPart{convmessage.TextPart{Text: "读取"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Collect(ctx); err == nil || !strings.Contains(err.Error(), "step budget exhausted (2 steps)") {
		t.Fatalf("硬停无正文应失败，得到 %v", err)
	}
	if len(m.requests) != 2 || len(h.messages) != 4 {
		t.Fatalf("预期两次推理、两条助手消息、一次纠错和一次硬停提醒，得到 %d 次推理和 %+v", len(m.requests), h.messages)
	}
	for _, msg := range h.messages {
		if msg.Role == convmessage.RoleTool {
			t.Fatal("执行了截断的调用")
		}
	}
	feedback := h.messages[1]
	if feedback.StepSeq != 1 || h.messages[3].Role != convmessage.RoleAssistant {
		t.Fatal(h.messages)
	}
	for _, msg := range m.requests[1].Messages {
		if msg.ID == feedback.ID && feedback.ID != "" {
			return
		}
	}
	t.Fatal("第二步未收到第一步的纠错反馈")
}

func Test发布增量后临时错误不重试(t *testing.T) {
	a := &ReActAgent{waitRetry: func(context.Context, time.Duration) error { t.Fatal("意外等待重试"); return nil }}
	_, err := a.callModelWithRetry(context.Background(), func(_ context.Context, _ agentmodel.LLMRequest, emit model.LLMStreamHandler) (model.LLMResponse, error) {
		if err := emit(agentmodel.LLMDelta{Text: "开始"}); err != nil {
			t.Fatal(err)
		}
		return model.LLMResponse{}, apperrors.ErrLLMRetryable
	}, agentmodel.LLMRequest{}, nil, nil)
	if !errors.Is(err, apperrors.ErrLLMRetryable) {
		t.Fatal(err)
	}
}
