package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// SubagentToolConfig 描述一个以异步子 Agent 工具形式暴露的 Agent。
//
// 如果委托被有意限制为一层，子 Agent 不应再注册 SubagentTool。
type SubagentToolConfig struct {
	// ToolName 是暴露给模型的工具名称。
	ToolName string
	// Description 是工具用途说明。
	Description string
	// AgentName 是子轮次要执行的已注册 Agent 名称。
	AgentName string
}

// SubagentTool 启动由 Runtime 管理的子轮次，并立即返回子轮次标识。
type SubagentTool struct {
	// manager 是创建和管理子轮次的 Runtime。
	manager *Manager
	// config 是子 Agent 工具配置。
	config SubagentToolConfig
}

// NewSubagentTool 校验配置并创建异步子 Agent 工具。
func NewSubagentTool(manager *Manager, config SubagentToolConfig) (*SubagentTool, error) {
	if manager == nil {
		return nil, fmt.Errorf("runtime: subagent manager is nil")
	}
	if strings.TrimSpace(config.AgentName) == "" {
		return nil, fmt.Errorf("runtime: subagent agent name is required")
	}
	if config.ToolName == "" {
		config.ToolName = "subagent"
	}
	if config.Description == "" {
		config.Description = "Start a child agent in its own turn. " +
			"Returns the child turn ID immediately; the runtime delivers the result later."
	}
	return &SubagentTool{manager: manager, config: config}, nil
}

// Definition 返回子 Agent 工具的名称、说明和 prompt 参数 schema。
func (t *SubagentTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        t.config.ToolName,
		Description: t.config.Description,
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"prompt":{
					"type":"string",
					"description":"Complete, self-contained task for the child agent."
				}
			},
			"required":["prompt"],
			"additionalProperties":false
		}`),
	}
}

// IsConcurrencySafe 报告子 Agent 启动工具可以与其他工具并发调用。
func (t *SubagentTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// Execute 解析 prompt 并启动一个独立会话中的子 Agent 轮次。
func (t *SubagentTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		// Prompt 是交给子 Agent 的完整、自包含任务。
		Prompt string `json:"prompt"`
	}
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	if strings.TrimSpace(input.Prompt) == "" {
		return domain.ToolResult{Content: "prompt is required", IsError: true}
	}

	handle, err := t.manager.StartSubagent(ctx, execution, t.config, input.Prompt)
	if err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}

	data, err := json.Marshal(struct {
		// ChildTurnID 是新建子轮次的标识。
		ChildTurnID string `json:"child_turn_id"`
		// Status 是子轮次启动时的状态。
		Status string `json:"status"`
	}{
		ChildTurnID: handle.Info().TurnID,
		Status:      string(handle.Status()),
	})
	if err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: string(data)}
}

// StartSubagent 创建子会话并启动子 Agent 轮次，同时建立结果回传监听。
//
// caller 是发起工具调用的轮次上下文：caller.TurnID 就是当前正在执行的
// 父轮次，所以用它查找父轮次句柄；caller.ParentTurnID 指的是父轮次
// 自己的上层轮次，这里不能使用。
func (m *Manager) StartSubagent(
	ctx context.Context,
	caller domain.ToolExecutionContext,
	config SubagentToolConfig,
	prompt string,
) (*TurnHandle, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(caller.TurnID) == "" {
		return nil, fmt.Errorf("runtime: subagent caller turn is required")
	}
	m.mu.RLock()
	callerHandle, exists := m.turnHandles[caller.TurnID]
	m.mu.RUnlock()
	if !exists {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, caller.TurnID)
	}
	callerInfo := callerHandle.Info()

	childSessionID := newSessionID()
	if _, err := m.CreateSession(
		context.WithoutCancel(ctx),
		CreateSessionRequest{
			ID:              childSessionID,
			Title:           subagentSessionTitle(prompt),
			ParentSessionID: callerInfo.SessionID,
		},
	); err != nil {
		return nil, err
	}
	message := domain.Message{
		ID:        nextRuntimeID("user"),
		SessionID: childSessionID,
		Role:      domain.RoleUser,
		Source: domain.MessageSource{
			Kind:         domain.MessageSourceAgent,
			ParentTurnID: callerInfo.TurnID,
		},
		Parts:     []domain.ContentPart{domain.TextPart{Text: prompt}},
		CreatedAt: time.Now(),
	}
	childHandle, err := m.StartTurn(
		context.WithoutCancel(ctx),
		StartTurnRequest{
			SessionID:    childSessionID,
			AgentName:    config.AgentName,
			ParentTurnID: callerInfo.TurnID,
			Input: domain.TurnInput{
				Messages: []domain.Message{message},
			},
		},
	)
	if err != nil {
		return nil, err
	}

	go m.watchSubagent(childHandle)
	return childHandle, nil
}

// subagentSessionTitle 用子任务提示生成子会话标题。
//
// 标题保留 sub_ 前缀便于在会话列表里识别子代理，提示折叠为单行并按字符
// 截断，避免一条长任务占满列表。
func subagentSessionTitle(prompt string) string {
	const maxRunes = 40
	text := strings.Join(strings.Fields(prompt), " ")
	if text == "" {
		return "subagent"
	}
	title := "sub_" + text
	runes := []rune(title)
	if len(runes) <= maxRunes {
		return title
	}
	return string(runes[:maxRunes]) + "…"
}

// watchSubagent 等待 Runtime 完成对子事件流的消费与结算，再回传子轮次结果。
//
// TurnHandle 的结果并非由这里直接读取模型输出，而是由 drainTurn 消费 Agent
// 事件流后写入；Wait 只负责等待该结算完成。
func (m *Manager) watchSubagent(handle *TurnHandle) {
	outcome, _ := handle.Wait(context.Background())
	m.deliverSubagentResult(outcome)
}

// deliverSubagentResult 把子轮次结果送回仍在运行的父轮次，或为已完成父轮次
// 启动后续轮次。
func (m *Manager) deliverSubagentResult(outcome TurnOutcome) {
	if outcome.Info.ParentTurnID == "" {
		return
	}

	m.mu.RLock()
	parent, exists := m.turnHandles[outcome.Info.ParentTurnID]
	m.mu.RUnlock()
	if !exists {
		return
	}

	message := subagentResultMessage(outcome, parent.Info().SessionID)
	if parent.Status() == TurnRunning {
		if err := parent.enqueue(domain.InboxNextStep, message); err == nil {
			return
		}
	}
	if parent.Status() != TurnCompleted {
		return
	}
	_ = m.startFollowupWithMessages(parent, []domain.Message{message})
}

// subagentResultMessage 将子轮次终态包装成发给父 Agent 的用户角色消息。
func subagentResultMessage(outcome TurnOutcome, parentSessionID string) domain.Message {
	content := fmt.Sprintf(
		`<subagent_result child_turn_id="%s" status="%s">`,
		outcome.Info.TurnID,
		outcome.Status,
	)
	if outcome.Result != nil {
		content += "\n" + turnMessageText(outcome.Result.Message)
	} else if outcome.Err != nil {
		content += "\n" + outcome.Err.Error()
	}
	content += "\n</subagent_result>"

	return domain.Message{
		ID:        nextRuntimeID("subagent"),
		SessionID: parentSessionID,
		Role:      domain.RoleUser,
		Source: domain.MessageSource{
			Kind:         domain.MessageSourceSubagent,
			ParentTurnID: outcome.Info.ParentTurnID,
			ChildTurnID:  outcome.Info.TurnID,
		},
		Parts:     []domain.ContentPart{domain.TextPart{Text: content}},
		CreatedAt: time.Now(),
	}
}

// turnMessageText 按顺序拼接消息中的所有文本分段。
func turnMessageText(message domain.Message) string {
	var text string
	for _, part := range message.Parts {
		switch value := part.(type) {
		case domain.TextPart:
			text += value.Text
		case *domain.TextPart:
			if value != nil {
				text += value.Text
			}
		}
	}
	return text
}

// handleTurnFinished 在轮次成功后更新缓存，并把遗留输入升级为后续轮次。
func (m *Manager) handleTurnFinished(handle *TurnHandle, outcome TurnOutcome) {
	if outcome.Status != TurnCompleted {
		return
	}
	if outcome.Result != nil {
		m.recordTurnResult(
			outcome.Info.SessionID,
			outcome.Info.TurnID,
			outcome.Info.TurnSequence,
			outcome.Result.Message,
		)
	}
	if handle.inbox == nil {
		return
	}
	nextStep := handle.inbox.DrainNextStep()
	nextTurn := handle.inbox.DrainNextTurn()
	pending := append(nextStep, nextTurn...)
	if len(pending) == 0 {
		return
	}
	_ = m.startFollowupWithMessages(handle, pending)
}

// startFollowupWithMessages 使用已经记录的输入消息启动同一 Agent 的后续轮次。
func (m *Manager) startFollowupWithMessages(
	handle *TurnHandle,
	messages []domain.Message,
) error {
	info := handle.Info()
	_, err := m.startTurn(
		context.Background(),
		StartTurnRequest{
			SessionID:    info.SessionID,
			AgentName:    info.AgentName,
			ParentTurnID: info.ParentTurnID,
			Input: domain.TurnInput{
				Messages: messages,
			},
		},
		true,
	)
	return err
}

// WaitChildren 等待一个轮次的直接子轮次，并递归等待其所有后代。
func (m *Manager) WaitChildren(ctx context.Context, parentTurnID string) error {
	if ctx == nil {
		return fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(parentTurnID) == "" {
		return fmt.Errorf("runtime: parent turn id is required")
	}

	m.mu.RLock()
	childIDs := make([]string, 0, len(m.children[parentTurnID]))
	for childID := range m.children[parentTurnID] {
		childIDs = append(childIDs, childID)
	}
	m.mu.RUnlock()

	for _, childID := range childIDs {
		m.mu.RLock()
		child := m.turnHandles[childID]
		m.mu.RUnlock()
		if child == nil {
			continue
		}
		if _, err := child.Wait(ctx); err != nil {
			return err
		}
		if err := m.WaitChildren(ctx, childID); err != nil {
			return err
		}
	}
	return nil
}

// SendMessageTool 允许父 Agent 引导运行中的子 Agent，或续跑已空闲的子 Agent。
type SendMessageTool struct {
	// manager 是查找子轮次并投递消息的 Runtime。
	manager *Manager
}

// NewSendMessageTool 创建向子 Agent 发送消息的工具。
func NewSendMessageTool(manager *Manager) *SendMessageTool {
	return &SendMessageTool{manager: manager}
}

// Definition 返回子 Agent 消息工具的描述和参数 schema。
func (t *SendMessageTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "send_message",
		Description: "Send a message to a child agent. A running child receives it at its next step; an idle child starts a new turn.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"child_turn_id":{"type":"string","description":"ID returned by a subagent tool."},
				"message":{"type":"string","description":"Message to deliver to the child."}
			},
			"required":["child_turn_id","message"],
			"additionalProperties":false
		}`),
	}
}

// IsConcurrencySafe 报告发送消息工具可以与其他工具并发调用。
func (t *SendMessageTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// Execute 解析参数并把消息发送给指定子轮次。
func (t *SendMessageTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	if t == nil || t.manager == nil {
		return domain.ToolResult{Content: "runtime: send message manager is nil", IsError: true}
	}
	var input struct {
		// ChildTurnID 是接收消息的子轮次标识。
		ChildTurnID string `json:"child_turn_id"`
		// Message 是要投递给子 Agent 的文本。
		Message string `json:"message"`
	}
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	if strings.TrimSpace(input.ChildTurnID) == "" {
		return domain.ToolResult{Content: "child_turn_id is required", IsError: true}
	}
	if strings.TrimSpace(input.Message) == "" {
		return domain.ToolResult{Content: "message is required", IsError: true}
	}
	if err := t.manager.SendMessage(ctx, execution, input.ChildTurnID, input.Message); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: "message queued"}
}

// SendMessage 校验父子关系后向运行中的子轮次注入消息，或续跑已完成的子轮次。
func (m *Manager) SendMessage(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	childTurnID string,
	text string,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.RLock()
	child, exists := m.turnHandles[childTurnID]
	m.mu.RUnlock()
	if !exists {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, childTurnID)
	}
	if child.Info().ParentTurnID != sender.TurnID {
		return fmt.Errorf(
			"%w: child %s parent is %s, caller is %s",
			apperrors.ErrRuntimeSubagentUnauthorized,
			childTurnID,
			child.Info().ParentTurnID,
			sender.TurnID,
		)
	}

	message := domain.Message{
		ID:        nextRuntimeID("agent_message"),
		SessionID: child.Info().SessionID,
		Role:      domain.RoleUser,
		Source: domain.MessageSource{
			Kind:         domain.MessageSourceAgent,
			ParentTurnID: sender.TurnID,
			ChildTurnID:  childTurnID,
		},
		Parts:     []domain.ContentPart{domain.TextPart{Text: text}},
		CreatedAt: time.Now(),
	}
	if err := child.enqueue(domain.InboxNextStep, message); err == nil {
		return nil
	}
	if child.Status() != TurnCompleted {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotRunning, childTurnID)
	}
	return m.startFollowupWithMessages(child, []domain.Message{message})
}

// newSessionID 生成新的会话标识。
func newSessionID() string {
	return nextRuntimeID("session")
}
