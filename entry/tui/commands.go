package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	rpc "github.com/jiawei666/egent/entry/client"
	"github.com/jiawei666/egent/pkg/imageproc"
	"github.com/jiawei666/egent/pkg/skillmention"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

const (
	// sessionEventBatchSize 是一次界面更新最多消费的会话事件数。
	sessionEventBatchSize = 64
	// sessionTitleMaxWidth 是用首轮输入生成会话标题时的最大显示宽度。
	sessionTitleMaxWidth = 40
)

// waitForSessionEvents 等待当前代次的会话事件，并尽可能批量取走已排队事件。
func waitForSessionEvents(
	events <-chan *egentv2.SessionEvent,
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
		batch := []*egentv2.SessionEvent{event}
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

// loadSkillsCommand 异步查询当前工作目录下的技能目录，供斜杠菜单使用。
func (m *model) loadSkillsCommand() tea.Cmd {
	client := m.client
	ctx := m.ctx
	directory := m.workingDirectory
	if client == nil || directory == "" {
		return nil
	}
	return func() tea.Msg {
		skills, err := client.ListSkills(ctx, directory)
		return skillsLoadedMessage{
			workingDirectory: directory,
			skills:           skills,
			err:              err,
		}
	}
}

// waitForMCPLoad 等待后台 MCP 加载结果。
func waitForMCPLoad(ready <-chan rpc.MCPLoadResult) tea.Cmd {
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
func (m *model) startTurnCommand(text string, images []*egentv2.Attachment) tea.Cmd {
	ctx := m.ctx
	client := m.client
	sessionID := m.sessionID
	directory := m.workingDirectory
	images = append([]*egentv2.Attachment(nil), images...)
	return func() tea.Msg {
		inputs, err := buildTurnInputs(ctx, client, directory, text, images)
		if err != nil {
			return turnStartedMessage{err: err}
		}
		turn, err := client.StartTurn(ctx, &egentv2.StartTurnRequest{
			SessionId: sessionID,
			Inputs:    inputs,
		})
		return turnStartedMessage{turnInfo: turn, err: err}
	}
}

// startSessionTurnCommand 按需创建会话和订阅，再启动首轮。
//
// 调用方必须保证当前没有运行中的轮次，并且已经记录用户输入。
func (m *model) startSessionTurnCommand(
	text string,
	images []*egentv2.Attachment,
) tea.Cmd {
	ctx := m.ctx
	client := m.client
	sessionID := m.sessionID
	sessionTitle := m.sessionTitle
	workingDirectory := m.workingDirectory
	needsCreate := sessionID == ""
	needsSubscription := m.subscription == nil
	title := sessionTitleFromInput(sessionTitle, text)
	images = append([]*egentv2.Attachment(nil), images...)

	return func() tea.Msg {
		inputs, err := buildTurnInputs(ctx, client, workingDirectory, text, images)
		if err != nil {
			return sessionReadyMessage{created: needsCreate, err: err}
		}
		var session *egentv2.Session
		if needsCreate {
			created, err := client.CreateSession(ctx, &egentv2.CreateSessionRequest{
				Title:      title,
				WorkingDir: workingDirectory,
			})
			if err != nil {
				return sessionReadyMessage{
					created: true,
					err:     fmt.Errorf("create session: %w", err),
				}
			}
			session = created
		} else {
			session = &egentv2.Session{Id: sessionID, Title: sessionTitle, WorkingDir: workingDirectory}
		}

		var subscription rpc.EventStream
		if needsSubscription {
			createdSubscription, err := client.SubscribeSession(ctx, session.GetId())
			if err != nil {
				return sessionReadyMessage{
					session: session,
					created: needsCreate,
					err:     fmt.Errorf("subscribe session: %w", err),
				}
			}
			subscription = createdSubscription
		}

		turnInfo, err := client.StartTurn(ctx, &egentv2.StartTurnRequest{
			SessionId: session.GetId(),
			Inputs:    inputs,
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
	images []*egentv2.Attachment,
	target egentv2.InboxTarget,
	kind actionKind,
) tea.Cmd {
	ctx := m.ctx
	client := m.client
	turnID := m.activeTurnID
	directory := m.workingDirectory
	images = append([]*egentv2.Attachment(nil), images...)
	return func() tea.Msg {
		inputs, err := buildTurnInputs(ctx, client, directory, text, images)
		if err == nil {
			err = client.InjectInput(ctx, &egentv2.InjectInputRequest{
				TurnId: turnID,
				Inputs: inputs,
				Target: target,
			})
		}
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

// buildTurnInputs 构造本轮输入：用户正文与图片，加上按 /技能名 点名的技能引用。
//
// 技能目录每次提交前向内核查询，技能正文由内核按会话工作目录展开；点名但
// 不存在的技能不提交，避免整个轮次因未知技能被拒绝。
func buildTurnInputs(
	ctx context.Context,
	client Client,
	workingDirectory string,
	text string,
	images []*egentv2.Attachment,
) ([]*egentv2.UserInput, error) {
	if client == nil {
		return nil, fmt.Errorf("tui: client is nil")
	}
	inputs := []*egentv2.UserInput{userInput(text, images)}
	catalog, err := client.ListSkills(ctx, workingDirectory)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	known := make(map[string]bool, len(catalog))
	for _, skill := range catalog {
		known[skill.GetName()] = true
	}
	for _, name := range skillmention.Names(text, func(name string) bool { return known[name] }) {
		inputs = append(inputs, &egentv2.UserInput{Parts: []*egentv2.InputPart{{
			Value: &egentv2.InputPart_SkillName{SkillName: name},
		}}})
	}
	return inputs, nil
}

// userInput 构造直接用户输入：正文分段在前、图片附件在后。
func userInput(text string, images []*egentv2.Attachment) *egentv2.UserInput {
	parts := make([]*egentv2.InputPart, 0, len(images)+1)
	if text != "" {
		parts = append(parts, &egentv2.InputPart{Value: &egentv2.InputPart_Text{Text: text}})
	}
	for _, image := range images {
		parts = append(parts, &egentv2.InputPart{
			Value: &egentv2.InputPart_Attachment{Attachment: image},
		})
	}
	return &egentv2.UserInput{Parts: parts}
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
					images: []*egentv2.Attachment{
						newImageAttachment(prepared.DataURL, image.FileName),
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

// startTime 返回当前时间，供消息时间戳使用。
func startTime() time.Time { return time.Now() }
