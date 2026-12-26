package agent

import (
	"context"
	"fmt"
	"time"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// newRuntimeNotice 构造一条注入模型的运行时反馈消息。
//
// Anthropic 只接受顶层 system 消息，因此统一使用 user 角色保留对话顺序；
// Source 标记为 Agent，表示这不是直接的人类输入。触发条件、文案和去重状态
// 由各自的调用方维护，这里只统一消息形态。
func newRuntimeNotice(
	turnContext *TurnContext,
	step int,
	text string,
) convmessage.Message {
	return convmessage.Message{
		ID:           newID("user"),
		SessionID:    turnContext.SessionID,
		TurnID:       turnContext.TurnID,
		TurnSequence: turnContext.TurnSequence,
		StepSeq:      step,
		Role:         convmessage.RoleUser,
		Source: convmessage.MessageSource{
			Kind: convmessage.MessageSourceAgent,
		},
		Parts: []convmessage.ContentPart{
			convmessage.TextPart{Text: text},
		},
		CreatedAt: time.Now(),
	}
}

// injectNotice 持久化一条运行时反馈，加入本轮模型上下文并发布注入事件。
//
// 返回追加后的消息切片；持久化失败时把步骤失败事件交给订阅者并返回错误。
func (a *ReActAgent) injectNotice(
	ctx context.Context,
	writer *eventWriter,
	turnContext *TurnContext,
	step int,
	text string,
	messages []convmessage.Message,
) ([]convmessage.Message, error) {
	persisted, err := a.persistMessages(
		ctx,
		[]convmessage.Message{newRuntimeNotice(turnContext, step, text)},
	)
	if err != nil {
		callErr := fmt.Errorf("agent: persist runtime notice: %w", err)
		writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventStepFailed,
			StepIndex: step,
			Err:       callErr,
		})
		return messages, callErr
	}
	messages = append(messages, persisted...)
	for index := range persisted {
		notice := persisted[index]
		writer.emit(agentturn.TurnEvent{
			Type:      agentturn.EventInputInjected,
			StepIndex: step,
			Message:   &notice,
		})
	}
	return messages, nil
}
