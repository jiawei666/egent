package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

const (
	// sessionEventBatchSize 是一次界面更新最多消费的会话事件数。
	sessionEventBatchSize = 64
)

// waitForSessionEvents 等待会话事件，并尽可能批量取走已经排队的事件。
func waitForSessionEvents(events <-chan runtime.SessionEvent) tea.Cmd {
	if events == nil {
		return nil
	}
	return func() tea.Msg {
		event, ok := <-events
		if !ok {
			return sessionClosedMessage{}
		}
		batch := []runtime.SessionEvent{event}
		for len(batch) < sessionEventBatchSize {
			select {
			case next, open := <-events:
				if !open {
					return sessionEventMessage{events: batch}
				}
				batch = append(batch, next)
			default:
				return sessionEventMessage{events: batch}
			}
		}
		return sessionEventMessage{events: batch}
	}
}

// startTurnCommand 异步启动一个新的 Agent 轮次。
func (m *model) startTurnCommand(text string) tea.Cmd {
	ctx := m.ctx
	client := m.client
	sessionID := m.sessionID
	agentName := m.agentName
	return func() tea.Msg {
		handle, err := client.StartTurn(ctx, runtime.StartTurnRequest{
			SessionID: sessionID,
			AgentName: agentName,
			Input: domain.TurnInput{
				Messages: []domain.Message{userMessage(text)},
			},
		})
		return turnStartedMessage{handle: handle, err: err}
	}
}

// interjectCommand 异步把输入注入当前轮次或后续轮次。
func (m *model) interjectCommand(
	text string,
	target domain.InboxTarget,
	kind actionKind,
) tea.Cmd {
	ctx := m.ctx
	client := m.client
	turnID := m.activeTurnID
	return func() tea.Msg {
		err := client.Interject(ctx, runtime.InterjectRequest{
			TurnID: turnID,
			Input: domain.TurnInput{
				Messages: []domain.Message{userMessage(text)},
			},
			Target: target,
		})
		return actionDoneMessage{
			kind:   kind,
			turnID: turnID,
			err:    err,
		}
	}
}

// userMessage 构造直接用户输入消息。
func userMessage(text string) domain.Message {
	return domain.Message{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: text},
		},
		Source: domain.MessageSource{
			Kind: domain.MessageSourceUser,
		},
		CreatedAt: time.Now(),
	}
}

// normalizedDraft 保留输入正文并去掉末尾换行。
func normalizedDraft(value string) string {
	return strings.TrimRight(value, "\r\n")
}
