package tui

import (
	"fmt"
	"github.com/jiawei666/egent/contract"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/core/runtime"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/pkg/imageproc"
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

// loadGoalCommand 异步查询当前会话的持久目标。
func (m *model) loadGoalCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	sessionID := m.sessionID
	generation := m.eventGeneration
	if client == nil || sessionID == "" {
		return nil
	}
	return func() tea.Msg {
		goal, err := client.Goal(ctx, sessionID)
		return goalLoadedMessage{
			generation: generation,
			goal:       goal,
			err:        err,
		}
	}
}

// loadTodoCommand 异步查询当前会话的清单。
func (m *model) loadTodoCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	sessionID := m.sessionID
	generation := m.eventGeneration
	if client == nil || sessionID == "" {
		return nil
	}
	return func() tea.Msg {
		todos, err := client.Todos(ctx, sessionID)
		return todoLoadedMessage{
			generation: generation,
			todos:      todos,
			err:        err,
		}
	}
}

// waitForMCPLoad 等待后台 MCP 加载结果。
func waitForMCPLoad(ready <-chan contract.MCPLoadResult) tea.Cmd {
	if ready == nil {
		return nil
	}
	return func() tea.Msg {
		result, ok := <-ready
		if !ok {
			return mcpLoadedMessage{}
		}
		return mcpLoadedMessage{result: result}
	}
}

// startTurnCommand 异步启动一个新的 Agent 轮次。
func (m *model) startTurnCommand(messages []domain.Message) tea.Cmd {
	ctx := m.ctx
	client := m.client
	sessionID := m.sessionID
	messages = append([]domain.Message(nil), messages...)
	return func() tea.Msg {
		turnInfo, err := client.StartTurn(ctx, runtime.StartTurnRequest{
			SessionID: sessionID,
			Input: domain.TurnInput{
				Messages: messages,
			},
		})
		return turnStartedMessage{turnInfo: turnInfo, err: err}
	}
}

// startSessionTurnCommand 按需创建会话和订阅，再启动首轮。
//
// 调用方必须保证当前没有运行中的轮次，并且已经记录用户输入。
func (m *model) startSessionTurnCommand(
	text string,
	messages []domain.Message,
) tea.Cmd {
	ctx := m.ctx
	client := m.client
	sessionID := m.sessionID
	sessionTitle := m.sessionTitle
	initialInstruction := m.initialInstruction
	workingDirectory := m.workingDirectory
	needsCreate := sessionID == ""
	needsSubscription := m.subscription == nil
	agentType := m.agentType
	title := sessionTitleFromInput(sessionTitle, text)
	messages = append([]domain.Message(nil), messages...)

	return func() tea.Msg {
		session := domain.Session{
			ID:                 sessionID,
			Title:              title,
			InitialInstruction: initialInstruction,
		}
		if needsCreate {
			created, err := client.CreateSession(ctx, runtime.CreateSessionRequest{
				Title:              title,
				WorkingDir:         workingDirectory,
				AgentType:          agentType,
				InitialInstruction: initialInstruction,
			})
			if err != nil {
				return sessionReadyMessage{
					err: fmt.Errorf("create session: %w", err),
				}
			}
			session = created
		}

		var subscription contract.EventStream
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

		turnInfo, err := client.StartTurn(ctx, runtime.StartTurnRequest{
			SessionID: session.ID,
			Input: domain.TurnInput{
				Messages: messages,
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
			turnInfo:     turnInfo,
			created:      needsCreate,
		}
	}
}

// interjectCommand 异步把输入注入当前轮次或后续轮次。
func (m *model) interjectCommand(
	text string,
	images []domain.ImagePart,
	target domain.InboxTarget,
	kind actionKind,
) tea.Cmd {
	ctx := m.ctx
	client := m.client
	turnID := m.activeTurnID
	images = append([]domain.ImagePart(nil), images...)
	return func() tea.Msg {
		err := client.Interject(ctx, runtime.InterjectRequest{
			TurnID: turnID,
			Input: domain.TurnInput{
				Messages: []domain.Message{userMessage(text, images)},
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
func userMessage(text string, images []domain.ImagePart) domain.Message {
	parts := make([]domain.ContentPart, 0, len(images)+1)
	if text != "" {
		parts = append(parts, domain.TextPart{Text: text})
	}
	for _, image := range images {
		parts = append(parts, image)
	}
	return domain.Message{
		Role:  domain.RoleUser,
		Parts: parts,
		Source: domain.MessageSource{
			Kind: domain.MessageSourceUser,
		},
		CreatedAt: time.Now(),
	}
}

// pasteClipboardCommand 读取剪贴板图片并处理；没有图片时回退为文本粘贴。
func (m *model) pasteClipboardCommand() tea.Cmd {
	ctx := m.ctx
	readImage := m.readClipboardImage
	readText := m.readClipboardText
	generation := m.imageGeneration
	return func() tea.Msg {
		if readImage != nil {
			image, err := readImage(ctx)
			if err == nil && len(image.Data) > 0 {
				prepared, prepareErr := imageproc.Prepare(
					image.Data,
					image.MediaType,
				)
				if prepareErr != nil {
					return imagePastedMessage{
						generation: generation,
						err:        prepareErr,
					}
				}
				return imagePastedMessage{
					generation: generation,
					taskCount:  1,
					images: []domain.ImagePart{
						{
							URL:     prepared.DataURL,
							AltText: image.FileName,
						},
					},
				}
			}
		}
		if ctx.Err() != nil {
			return imagePastedMessage{
				generation: generation,
				err:        ctx.Err(),
			}
		}
		if readText != nil {
			text, err := readText()
			if err == nil && text != "" {
				if paths := imagePathsFromText(text); len(paths) > 0 {
					images, loadErr := loadImagePaths(paths)
					return imagePastedMessage{
						generation: generation,
						taskCount:  1,
						images:     images,
						err:        loadErr,
					}
				}
				return clipboardTextPastedMessage{
					generation: generation,
					text:       text,
				}
			}
		}
		return imagePastedMessage{
			generation: generation,
			taskCount:  1,
			err:        errClipboardImageUnavailable,
		}
	}
}

// normalizedDraft 保留输入正文并去掉末尾换行。
func normalizedDraft(value string) string {
	return strings.TrimRight(value, "\r\n")
}
