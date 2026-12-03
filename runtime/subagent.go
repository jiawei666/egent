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
// 当前架构只有 main/sub 两层，子 Agent 的工具目录不注册 SubagentTool。
type SubagentToolConfig struct {
	// ToolName 是暴露给模型的工具名称。
	ToolName string
	// Description 是工具用途说明。
	Description string
	// AgentType 是子轮次要执行的已注册 Agent 类型。
	AgentType domain.AgentType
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
	if strings.TrimSpace(string(config.AgentType)) == "" {
		return nil, fmt.Errorf("runtime: subagent agent type is required")
	}
	if config.ToolName == "" {
		config.ToolName = "subagent"
	}
	if config.Description == "" {
		config.Description = "Start a child agent in its own turn. " +
			"Returns the child turn ID immediately; the child reports progress and " +
			"final results with send_message."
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

// StartSubagent 创建子会话并启动子 Agent 轮次。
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
	if strings.TrimSpace(callerInfo.ParentTurnID) != "" {
		return nil, fmt.Errorf(
			"%w: turn %s is already a subagent turn",
			apperrors.ErrRuntimeSubagentDepth,
			callerInfo.TurnID,
		)
	}

	childSessionID := newSessionID()
	if _, err := m.CreateSession(
		context.WithoutCancel(ctx),
		CreateSessionRequest{
			ID:              childSessionID,
			Title:           subagentSessionTitle(prompt),
			ParentSessionID: callerInfo.SessionID,
			AgentType:       config.AgentType,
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
			ParentTurnID: callerInfo.TurnID,
			Input: domain.TurnInput{
				Messages: []domain.Message{message},
			},
		},
	)
	if err != nil {
		return nil, err
	}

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

// SendMessageTool 允许父、子 Agent 使用同一个入口互发消息。
//
// target 可以是 parent/main，也可以是子轮次标识；Runtime 只按目标轮次
// 所在会话投递，不再校验调用方与目标的父子归属。
type SendMessageTool struct {
	// manager 是查找目标轮次并投递消息的 Runtime。
	manager *Manager
}

// NewSendMessageTool 创建父子 Agent 共用的消息工具。
func NewSendMessageTool(manager *Manager) *SendMessageTool {
	return &SendMessageTool{manager: manager}
}

// Definition 返回父子 Agent 共用消息工具的描述和参数 schema。
func (t *SendMessageTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "send_message",
		Description: "Send a message to another agent by turn id. Use target \"parent\" " +
			"(or \"main\") from a subagent, or the child turn id returned by the subagent " +
			"tool from the main agent. A running target reads it at its next step; an idle " +
			"target starts a new turn with the message. You may call this multiple times.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"target":{"type":"string","description":"\"parent\"/\"main\" for the parent agent, or a child turn id."},
				"message":{"type":"string","description":"Message to deliver to the target agent."}
			},
			"required":["target","message"],
			"additionalProperties":false
		}`),
	}
}

// IsConcurrencySafe 报告发送消息工具可以与其他工具并发调用。
func (t *SendMessageTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// Execute 解析参数并把消息投递给目标 Agent。
func (t *SendMessageTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	if t == nil || t.manager == nil {
		return domain.ToolResult{Content: "runtime: send message manager is nil", IsError: true}
	}
	var input struct {
		// Target 是 parent/main 或接收消息的轮次标识。
		Target string `json:"target"`
		// Message 是要投递给目标 Agent 的文本。
		Message string `json:"message"`
	}
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	if strings.TrimSpace(input.Target) == "" {
		return domain.ToolResult{Content: "target is required", IsError: true}
	}
	if strings.TrimSpace(input.Message) == "" {
		return domain.ToolResult{Content: "message is required", IsError: true}
	}
	if err := t.manager.SendMessageTo(ctx, execution, input.Target, input.Message); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: "message delivered"}
}

// SendMessageTo 解析 parent/main，其余 target 直接作为目标轮次标识。
func (m *Manager) SendMessageTo(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	target string,
	text string,
) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("runtime: message target is required")
	}
	if isParentMessageTarget(target) {
		return m.sendToParent(ctx, sender, text)
	}
	return m.SendMessage(ctx, sender, target, text)
}

// sendToParent 把消息投递给发送方所在的父 Agent 会话。
//
// 发送方轮次仍带父轮次时沿用按轮次投递，保持既有的入队和溯源行为。
// 用户从子会话界面手动发起新轮次、或进程重启后继续对话时，父轮次句柄
// 已经不在内存中，此时按父会话投递，父轮次标识只用于消息来源记录。
func (m *Manager) sendToParent(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	text string,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if senderHandle := m.lookupTurnHandle(sender.TurnID); senderHandle != nil {
		if parentTurnID := strings.TrimSpace(senderHandle.Info().ParentTurnID); parentTurnID != "" {
			return m.SendMessage(ctx, sender, parentTurnID, text)
		}
	}

	callerSessionID := m.callerSessionID(sender)
	if callerSessionID == "" {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, sender.TurnID)
	}
	parentSessionID := m.parentSessionIDOf(ctx, callerSessionID)
	if parentSessionID == "" {
		return fmt.Errorf(
			"%w: turn %s has no parent",
			apperrors.ErrRuntimeSubagentUnauthorized,
			sender.TurnID,
		)
	}

	// 父会话仍有轮次句柄时，沿用该轮次所在的会话和父轮次关系投递。
	if handle := m.latestTurnHandle(parentSessionID); handle != nil {
		return m.deliverToSession(
			ctx,
			handle.Info().SessionID,
			handle.Info().ParentTurnID,
			domain.MessageSource{
				Kind:         domain.MessageSourceSubagent,
				ParentTurnID: handle.Info().TurnID,
				ChildTurnID:  sender.TurnID,
			},
			text,
		)
	}

	// 父轮次只存在于持久化历史：按会话投递，不再要求父轮次句柄存在。
	return m.deliverToSession(
		ctx,
		parentSessionID,
		"",
		domain.MessageSource{
			Kind:         domain.MessageSourceSubagent,
			ParentTurnID: m.recoverParentTurnID(ctx, callerSessionID),
			ChildTurnID:  sender.TurnID,
		},
		text,
	)
}

// parentSessionIDOf 返回子会话的父会话标识。
//
// 父子关系只来自会话仓储的 parent_session_id。没有仓储或查不到时
// 视为没有父会话，不用内存中的轮次句柄猜测：那些句柄同样源自会话
// 事实，仓储缺失时并不比它更可信。
func (m *Manager) parentSessionIDOf(ctx context.Context, sessionID string) string {
	if m.sessionRepo == nil {
		return ""
	}
	session, err := m.sessionRepo.Get(ctx, sessionID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(session.ParentSessionID)
}

// latestTurnHandle 返回指定会话最近启动的轮次句柄；没有轮次时返回 nil。
func (m *Manager) latestTurnHandle(sessionID string) *TurnHandle {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var latest *TurnHandle
	for _, handle := range m.turnHandles {
		if handle.info.SessionID != sessionID {
			continue
		}
		if latest == nil || handle.startedAt.After(latest.startedAt) {
			latest = handle
		}
	}
	return latest
}

// recoverParentTurnID 从子会话消息的来源记录中恢复派生该会话的父轮次标识。
//
// 子会话的首条输入消息带有 source.parent_turn_id，因此进程重启后依然
// 可以还原父子关系；没有仓储或没有来源记录时返回空字符串。
func (m *Manager) recoverParentTurnID(ctx context.Context, sessionID string) string {
	if m.messageRepo == nil {
		return ""
	}
	messages, err := m.messageRepo.List(ctx, sessionID)
	if err != nil {
		return ""
	}
	for _, message := range messages {
		if parentTurnID := strings.TrimSpace(message.Source.ParentTurnID); parentTurnID != "" {
			return parentTurnID
		}
	}
	return ""
}

// isParentMessageTarget 报告 target 是否表示父 Agent。
func isParentMessageTarget(target string) bool {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "parent", "main":
		return true
	default:
		return false
	}
}

// SendMessage 向目标轮次所在会话投递消息。
//
// 不校验调用方与目标的父子归属：运行中的目标轮次进入下一步收件箱，
// 空闲目标会启动一个新轮次。存在性与会话关闭状态仍然校验。
func (m *Manager) SendMessage(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	targetTurnID string,
	text string,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target := m.lookupTurnHandle(targetTurnID)
	if target == nil {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, targetTurnID)
	}

	source := domain.MessageSource{
		Kind:         domain.MessageSourceAgent,
		ParentTurnID: sender.TurnID,
		ChildTurnID:  target.Info().TurnID,
	}
	if senderHandle := m.lookupTurnHandle(sender.TurnID); senderHandle != nil &&
		strings.TrimSpace(senderHandle.Info().ParentTurnID) == target.Info().TurnID {
		source = domain.MessageSource{
			Kind:         domain.MessageSourceSubagent,
			ParentTurnID: target.Info().TurnID,
			ChildTurnID:  sender.TurnID,
		}
	}

	return m.deliverToSession(
		ctx,
		target.Info().SessionID,
		target.Info().ParentTurnID,
		source,
		text,
	)
}

// deliverToSession 向会话投递一条 Agent 消息。
//
// parentTurnID 是目标会话中本次投递挂靠的父轮次，用于启动后续轮次时的
// 父子关联；目标轮次已不可用时为空。
func (m *Manager) deliverToSession(
	ctx context.Context,
	sessionID string,
	parentTurnID string,
	source domain.MessageSource,
	text string,
) error {
	if m.sessionClosed(ctx, sessionID) {
		return fmt.Errorf(
			"%w: %s",
			apperrors.ErrRuntimeSubagentClosed,
			sessionID,
		)
	}
	message := domain.Message{
		ID:        nextRuntimeID("agent_message"),
		SessionID: sessionID,
		Role:      domain.RoleUser,
		Source:    source,
		Parts:     []domain.ContentPart{domain.TextPart{Text: text}},
		CreatedAt: time.Now(),
	}
	return m.dispatchToSession(ctx, sessionID, parentTurnID, message)
}

// dispatchToSession 把消息交给会话中正在运行的轮次，或启动一个新轮次。
//
// 多次并发发送时由 sendMu 串行化“没有运行轮次就启动”的判断，避免同一
// 会话同时出现多个后续轮次。子轮次结束后工具上下文会被取消，新轮次必须
// 脱离该取消信号运行。
func (m *Manager) dispatchToSession(
	ctx context.Context,
	sessionID string,
	parentTurnID string,
	message domain.Message,
) error {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	if running := m.latestRunningTurn(sessionID); running != nil {
		if err := running.enqueue(domain.InboxNextStep, message); err == nil {
			return nil
		}
	}
	if _, err := m.startTurn(
		context.WithoutCancel(ctx),
		StartTurnRequest{
			SessionID:    sessionID,
			ParentTurnID: parentTurnID,
			Input: domain.TurnInput{
				Messages: []domain.Message{message},
			},
		},
		true,
	); err != nil {
		return fmt.Errorf("runtime: start follow-up turn: %w", err)
	}
	return nil
}

// CloseSubagent 关闭子 Agent 会话，并取消该会话仍在运行的轮次。
func (m *Manager) CloseSubagent(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	childTurnID string,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	child := m.lookupTurnHandle(childTurnID)
	if child == nil {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, childTurnID)
	}
	childSessionID := child.Info().SessionID
	if !m.callerOwnsSession(ctx, sender, childSessionID) {
		return fmt.Errorf(
			"%w: child session %s caller turn %s",
			apperrors.ErrRuntimeSubagentUnauthorized,
			childSessionID,
			sender.TurnID,
		)
	}
	// 当前只有 main/sub 两层，子会话不会再有子会话。
	m.cancelSessionTurns(childSessionID)
	if m.sessionRepo != nil {
		if err := m.sessionRepo.Close(ctx, childSessionID, time.Now()); err != nil {
			return fmt.Errorf("runtime: close subagent session: %w", err)
		}
	}
	return nil
}

// CloseSubagentTool 允许父 Agent 关闭并移除一个子 Agent 会话。
type CloseSubagentTool struct {
	// manager 是取消子轮次并标记会话关闭的 Runtime。
	manager *Manager
}

// NewCloseSubagentTool 创建关闭子 Agent 的工具。
func NewCloseSubagentTool(manager *Manager) *CloseSubagentTool {
	return &CloseSubagentTool{manager: manager}
}

// Definition 返回关闭子 Agent 工具的描述和参数 schema。
func (t *CloseSubagentTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "close_subagent",
		Description: "Close a child agent started by the subagent tool. Cancels its running " +
			"turns, removes it from the subagent list, and rejects further messages.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"child_turn_id":{"type":"string","description":"ID returned by a subagent tool."}
			},
			"required":["child_turn_id"],
			"additionalProperties":false
		}`),
	}
}

// IsConcurrencySafe 报告关闭子 Agent 可以与其他工具并发调用。
func (t *CloseSubagentTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// Execute 解析参数并关闭指定子 Agent 会话。
func (t *CloseSubagentTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	if t == nil || t.manager == nil {
		return domain.ToolResult{Content: "runtime: close subagent manager is nil", IsError: true}
	}
	var input struct {
		// ChildTurnID 是要关闭的子轮次标识。
		ChildTurnID string `json:"child_turn_id"`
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
	if err := t.manager.CloseSubagent(ctx, execution, input.ChildTurnID); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: "subagent closed"}
}

// lookupTurnHandle 按标识返回轮次句柄。
func (m *Manager) lookupTurnHandle(turnID string) *TurnHandle {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.turnHandles[turnID]
}

// callerSessionID 返回工具调用方所在会话。
func (m *Manager) callerSessionID(sender domain.ToolExecutionContext) string {
	if sessionID := strings.TrimSpace(sender.SessionID); sessionID != "" {
		return sessionID
	}
	handle := m.lookupTurnHandle(sender.TurnID)
	if handle == nil {
		return ""
	}
	return handle.Info().SessionID
}

// callerOwnsSession 报告 childSessionID 是否是调用方会话的直接子会话。
func (m *Manager) callerOwnsSession(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	childSessionID string,
) bool {
	callerSessionID := m.callerSessionID(sender)
	if callerSessionID == "" {
		return false
	}
	if m.sessionRepo != nil {
		session, err := m.sessionRepo.Get(ctx, childSessionID)
		if err == nil && session.ParentSessionID != "" {
			return session.ParentSessionID == callerSessionID
		}
	}

	// 没有会话仓储时用轮次的父轮次身份兜底；同一父会话的后续轮次
	// 仍然可以管理该子会话。
	m.mu.RLock()
	parentTurnID := ""
	for _, handle := range m.turnHandles {
		if handle.info.SessionID == childSessionID && handle.info.ParentTurnID != "" {
			parentTurnID = handle.info.ParentTurnID
			break
		}
	}
	parent := m.turnHandles[parentTurnID]
	m.mu.RUnlock()
	return parent != nil && parent.info.SessionID == callerSessionID
}

// sessionClosed 报告会话是否已经被关闭。
func (m *Manager) sessionClosed(ctx context.Context, sessionID string) bool {
	if m.sessionRepo == nil {
		return false
	}
	session, err := m.sessionRepo.Get(ctx, sessionID)
	return err == nil && !session.ClosedAt.IsZero()
}

// cancelSessionTurns 取消会话中所有仍在运行的轮次。
func (m *Manager) cancelSessionTurns(sessionID string) {
	m.mu.RLock()
	handles := make([]*TurnHandle, 0, 1)
	for _, handle := range m.turnHandles {
		if handle.info.SessionID == sessionID {
			handles = append(handles, handle)
		}
	}
	m.mu.RUnlock()
	for _, handle := range handles {
		if handle.Status() != TurnRunning {
			continue
		}
		_ = handle.cancel()
	}
}

// newSessionID 生成新的会话标识。
func newSessionID() string {
	return nextRuntimeID("session")
}
