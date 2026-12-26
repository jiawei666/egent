package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/application/model"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// LLMSummarizer 通过一次独立模型调用执行压缩指令。
//
// 复放历史后会追加压缩指令作为最后一条用户消息，以保持对提示缓存友好的请求
// 结构。摘要器只接受文本输出。
type LLMSummarizer struct {
	// model 是执行摘要请求的语言模型。
	model model.LLM
	// modelName 是请求未指定模型时使用的默认模型标识。
	modelName string
}

// NewLLMSummarizer 创建一个由指定语言模型驱动的摘要器。
func NewLLMSummarizer(model model.LLM, modelName string) *LLMSummarizer {
	return &LLMSummarizer{
		model:     model,
		modelName: modelName,
	}
}

// Summarize 把给定历史压缩为固定八章节的 Markdown 检查点。
func (s *LLMSummarizer) Summarize(
	ctx context.Context,
	request modelcontext.SummaryRequest,
) (modelcontext.SummaryResult, error) {
	if s == nil || s.model == nil {
		return modelcontext.SummaryResult{}, fmt.Errorf("context: summarizer model is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	messages := cloneMessages(request.Messages)
	messages = append(messages, convmessage.Message{
		Role:  convmessage.RoleUser,
		Parts: []convmessage.ContentPart{convmessage.TextPart{Text: modelcontext.CompactionInstruction}},
	})

	modelName := request.Model
	if modelName == "" {
		modelName = s.modelName
	}
	maxTokens := request.MaxTokens
	if maxTokens <= 0 {
		maxTokens = modelcontext.DefaultSummaryMaxTokens
	}
	response, err := s.model.Generate(ctx, agentmodel.LLMRequest{
		Model:              modelName,
		InitialInstruction: request.InitialInstruction,
		Messages:           messages,
		MaxTokens:          maxTokens,
	})
	if err != nil {
		return modelcontext.SummaryResult{}, fmt.Errorf("context: summarize: %w", err)
	}
	if response.StopReason == agentmodel.LLMStopReasonMaxTokens {
		return modelcontext.SummaryResult{}, fmt.Errorf(
			"context: summarization truncated at %d max tokens",
			maxTokens,
		)
	}

	text := contextMessageText(response.Message)
	if strings.TrimSpace(text) == "" {
		return modelcontext.SummaryResult{}, fmt.Errorf("context: summarization produced no text")
	}
	return modelcontext.SummaryResult{
		Text:  text,
		Model: modelName,
		Usage: response.Usage,
	}, nil
}

// contextMessageText 提取消息中所有文本分段并按顺序拼接。
func contextMessageText(message convmessage.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.TextPart:
			text.WriteString(value.Text)
		case *convmessage.TextPart:
			if value != nil {
				text.WriteString(value.Text)
			}
		}
	}
	return text.String()
}

// 摘要器满足消费方定义的最小端口。
var _ modelcontext.Summarizer = (*LLMSummarizer)(nil)
