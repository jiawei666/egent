package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

const (
	// sessionEventBatchSize 是一次界面更新最多消费的会话事件数。
	sessionEventBatchSize = 64
	// sessionTitleMaxWidth 是用首轮输入生成会话标题时的最大显示宽度。
	sessionTitleMaxWidth = 40
)

// waitForSessionEvents 等待当前代次的会话事件，并尽可能批量取走已排队事件。
func waitForSessionEvents(
	events <-chan runtime.SessionEvent,
	generation uint64,
) tea.Cmd {
	if events == nil {
		return nil
	}
	return func() tea.Msg {
		event, ok := <-events
		if !ok {
			return sessionClosedMessage{generation: generation}
		}
		batch := []runtime.SessionEvent{event}
		for len(batch) < sessionEventBatchSize {
			select {
			case next, open := <-events:
				if !open {
					return sessionEventMessage{
						generation: generation,
						events:     batch,
					}
				}
				batch = append(batch, next)
			default:
				return sessionEventMessage{
					generation: generation,
					events:     batch,
				}
			}
		}
		return sessionEventMessage{
			generation: generation,
			events:     batch,
		}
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

// startSessionTurnCommand 按需创建会话和订阅，再启动首轮。
//
// 调用方必须保证当前没有运行中的轮次，并且已经记录用户输入。
func (m *model) startSessionTurnCommand(text string) tea.Cmd {
	ctx := m.ctx
	client := m.client
	sessionID := m.sessionID
	sessionTitle := m.sessionTitle
	initialInstruction := m.initialInstruction
	needsCreate := sessionID == ""
	needsSubscription := m.subscription == nil
	agentName := m.agentName
	title := sessionTitleFromInput(sessionTitle, text)

	return func() tea.Msg {
		session := domain.Session{
			ID:                 sessionID,
			Title:              title,
			InitialInstruction: initialInstruction,
		}
		if needsCreate {
			created, err := client.CreateSession(ctx, runtime.CreateSessionRequest{
				Title:              title,
				InitialInstruction: initialInstruction,
			})
			if err != nil {
				return sessionReadyMessage{
					err: fmt.Errorf("create session: %w", err),
				}
			}
			session = created
		}

		var subscription *runtime.SessionSubscription
		if needsSubscription {
			createdSubscription, err := client.SubscribeSession(ctx, session.ID)
			if err != nil {
				return sessionReadyMessage{
					session: session,
					created: needsCreate,
					err:     fmt.Errorf("subscribe session: %w", err),
				}
			}
			subscription = createdSubscription
		}

		handle, err := client.StartTurn(ctx, runtime.StartTurnRequest{
			SessionID: session.ID,
			AgentName: agentName,
			Input: domain.TurnInput{
				Messages: []domain.Message{userMessage(text)},
			},
		})
		if err != nil {
			return sessionReadyMessage{
				session:      session,
				subscription: subscription,
				created:      needsCreate,
				err:          fmt.Errorf("start turn: %w", err),
			}
		}
		return sessionReadyMessage{
			session:      session,
			subscription: subscription,
			handle:       handle,
			created:      needsCreate,
		}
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

// sessionTitleFromInput 用首轮用户输入生成会话标题。
//
// 多行输入折叠为单行，空白输入沿用 fallback；超长标题按显示宽度截断，
// 避免恢复列表被单条会话占满一整行。
func sessionTitleFromInput(fallback string, input string) string {
	title := oneLine(input)
	if title == "" {
		return fallback
	}
	if ansi.StringWidth(title) <= sessionTitleMaxWidth {
		return title
	}
	return ansi.Truncate(title, sessionTitleMaxWidth, "…")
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
