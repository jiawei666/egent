package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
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
	if strings.TrimSpace(config.Description) == "" {
		return nil, fmt.Errorf("runtime: subagent description is required")
	}
	if config.ToolName == "" {
		config.ToolName = "subagent"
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
		m.saveContextAnchor(outcome.Info.SessionID, outcome.Result.ContextAnchor)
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

// saveContextAnchor 保存本轮最后一条真实请求的用量锚。
//
// 锚只在轮次终态写一次，不跟进每一步：轮次内用内存锚，跨进程才需要持久化。
func (m *Manager) saveContextAnchor(sessionID string, anchor *domain.ContextAnchor) {
	if anchor == nil || m.sessionRepo == nil {
		return
	}
	if sessionID == "" {
		return
	}
	if err := m.sessionRepo.SaveContextAnchor(context.Background(), sessionID, *anchor); err != nil {
		slog.Warn(
			"save context anchor",
			"session_id", sessionID,
			"error", err,
		)
	}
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

// SubagentCloseResult 描述一次关闭子 Agent 的尝试结果。
type SubagentCloseResult struct {
	// SessionID 是子 Agent 会话标识。
	SessionID string `json:"session_id"`
	// TurnID 是该会话最近一个轮次的标识；本进程没有它的轮次时为空。
	TurnID string `json:"turn_id,omitempty"`
	// Title 是子会话标题。
	Title string `json:"title,omitempty"`
	// Status 是关闭前的轮次状态；本进程没有它的轮次时为空。
	Status TurnStatus `json:"status,omitempty"`
	// Closed 表示会话已经关闭。
	Closed bool `json:"closed"`
	// Error 是该子 Agent 没有关闭的原因；关闭成功时为空。
	Error string `json:"error,omitempty"`
}

// CloseSubagent 关闭调用方所属的子 Agent 会话。
//
// target 可以是子轮次标识、子会话标识，或 all（关闭调用方会话下全部尚未
// 关闭的子会话）。子会话仍有运行中的轮次时默认拒绝，避免把还没发出最终
// 报告的活干掉；force 为 true 时才取消该轮次再关闭。
func (m *Manager) CloseSubagent(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	target string,
	force bool,
) ([]SubagentCloseResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, fmt.Errorf("runtime: subagent target is required")
	}
	if m.sessionRepo == nil {
		return nil, fmt.Errorf("runtime: session repository is not configured")
	}
	if strings.EqualFold(target, "all") {
		return m.closeAllSubagents(ctx, sender, force)
	}
	sessionID, err := m.resolveSubagentSession(ctx, target)
	if err != nil {
		return nil, err
	}
	result, err := m.closeSubagentSession(ctx, sender, sessionID, force)
	if err != nil {
		return nil, err
	}
	return []SubagentCloseResult{result}, nil
}

// resolveSubagentSession 把子轮次标识或子会话标识解析为子会话。
//
// 进程重启后子轮次的句柄已经不在内存，按子会话标识也能找回目标，
// 否则模型永远无法回收重启前创建的子 Agent。
func (m *Manager) resolveSubagentSession(
	ctx context.Context,
	target string,
) (string, error) {
	if child := m.lookupTurnHandle(target); child != nil {
		return child.Info().SessionID, nil
	}
	if m.sessionRepo != nil {
		if session, err := m.sessionRepo.Get(ctx, target); err == nil {
			return session.ID, nil
		}
	}
	return "", fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, target)
}

// closeAllSubagents 关闭调用方会话下全部尚未关闭的子会话。
//
// 单个子会话的失败写进结果而不中断其余会话。
func (m *Manager) closeAllSubagents(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	force bool,
) ([]SubagentCloseResult, error) {
	callerSessionID := m.callerSessionID(sender)
	if callerSessionID == "" {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, sender.TurnID)
	}
	children, err := m.sessionRepo.ListChildren(ctx, callerSessionID)
	if err != nil {
		return nil, fmt.Errorf("runtime: list child sessions: %w", err)
	}
	results := make([]SubagentCloseResult, 0, len(children))
	for _, child := range children {
		result, closeErr := m.closeSubagentSession(ctx, sender, child.ID, force)
		if closeErr != nil {
			result = SubagentCloseResult{
				SessionID: child.ID,
				Title:     child.Title,
				Error:     closeErr.Error(),
			}
		}
		results = append(results, result)
	}
	return results, nil
}

// closeSubagentSession 校验归属并关闭一个子会话。
func (m *Manager) closeSubagentSession(
	ctx context.Context,
	sender domain.ToolExecutionContext,
	sessionID string,
	force bool,
) (SubagentCloseResult, error) {
	if m.callerSessionID(sender) == sessionID ||
		!m.callerOwnsSession(ctx, sender, sessionID) {
		return SubagentCloseResult{}, fmt.Errorf(
			"%w: child session %s caller turn %s",
			apperrors.ErrRuntimeSubagentUnauthorized,
			sessionID,
			sender.TurnID,
		)
	}
	session, err := m.sessionRepo.Get(ctx, sessionID)
	if err != nil {
		return SubagentCloseResult{}, fmt.Errorf(
			"runtime: load subagent session %s: %w",
			sessionID,
			err,
		)
	}
	result := SubagentCloseResult{SessionID: sessionID, Title: session.Title}
	if child := m.latestTurnHandle(sessionID); child != nil {
		result.TurnID = child.Info().TurnID
	}
	result.Status = m.sessionTurnStatus(sessionID)
	if result.Status == TurnRunning {
		if !force {
			result.Error = "subagent is still running: wait for its report, or pass force=true to cancel it"
			return result, nil
		}
		// 当前只有 main/sub 两层，子会话不会再有子会话。
		m.cancelSessionTurns(sessionID)
	}
	if err := m.sessionRepo.Close(ctx, sessionID, time.Now()); err != nil {
		return SubagentCloseResult{}, fmt.Errorf("runtime: close subagent session: %w", err)
	}
	result.Closed = true
	return result, nil
}

// SubagentEntry 描述一个仍未关闭的子 Agent 会话。
type SubagentEntry struct {
	// SessionID 是子会话标识，也是 close_subagent 的可用目标。
	SessionID string `json:"session_id"`
	// TurnID 是该会话最近一个轮次的标识；本进程没有它的轮次时为空。
	TurnID string `json:"turn_id,omitempty"`
	// Title 是子会话标题。
	Title string `json:"title"`
	// Status 是该会话最近一个轮次的状态；本进程没有它的轮次时为空。
	Status TurnStatus `json:"status,omitempty"`
}

// ListSubagents 返回调用方会话下全部仍未关闭的子 Agent 会话。
//
// 会话清单来自会话仓储，进程重启后依然可见；轮次状态来自本进程内存中的
// 轮次句柄，句柄不存在时留空。
func (m *Manager) ListSubagents(
	ctx context.Context,
	callerSessionID string,
) ([]SubagentEntry, error) {
	callerSessionID = strings.TrimSpace(callerSessionID)
	if callerSessionID == "" {
		return nil, fmt.Errorf("runtime: caller session id is required")
	}
	entries, err := m.SessionTree(ctx, callerSessionID)
	if err != nil {
		return nil, err
	}
	subagents := make([]SubagentEntry, 0, len(entries))
	for _, entry := range entries {
		// SessionTree 首项是根会话，不是子 Agent。
		if entry.Session.ID == callerSessionID {
			continue
		}
		subagent := SubagentEntry{
			SessionID: entry.Session.ID,
			Title:     entry.Session.Title,
			Status:    entry.Status,
		}
		if child := m.latestTurnHandle(entry.Session.ID); child != nil {
			subagent.TurnID = child.Info().TurnID
		}
		subagents = append(subagents, subagent)
	}
	return subagents, nil
}

// ListSubagentsTool 列出调用方会话下仍未关闭的子 Agent 会话。
type ListSubagentsTool struct {
	// manager 是读取会话树并组合轮次状态的 Runtime。
	manager *Manager
}

// NewListSubagentsTool 创建列出子 Agent 的工具。
func NewListSubagentsTool(manager *Manager) *ListSubagentsTool {
	return &ListSubagentsTool{manager: manager}
}

// Definition 返回列出子 Agent 工具的描述和参数 schema。
func (t *ListSubagentsTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "list_subagents",
		Description: "List the child agents started by the subagent tool that are still open. " +
			"Each entry has the child session id, its last turn id, title and status.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{},
			"additionalProperties":false
		}`),
	}
}

// IsConcurrencySafe 报告列出子 Agent 可以与其他工具并发调用。
func (t *ListSubagentsTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// Execute 列出调用方会话下仍未关闭的子 Agent 会话。
func (t *ListSubagentsTool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	_ json.RawMessage,
) domain.ToolResult {
	if t == nil || t.manager == nil {
		return domain.ToolResult{Content: "runtime: list subagents manager is nil", IsError: true}
	}
	subagents, err := t.manager.ListSubagents(ctx, t.manager.callerSessionID(execution))
	if err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	data, err := json.Marshal(struct {
		// Subagents 是仍未关闭的子 Agent 会话。
		Subagents []SubagentEntry `json:"subagents"`
		// Count 是子 Agent 会话数量。
		Count int `json:"count"`
	}{
		Subagents: subagents,
		Count:     len(subagents),
	})
	if err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: string(data)}
}

// CloseSubagentTool 允许父 Agent 关闭并移除子 Agent 会话。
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
		Description: "Close a child agent started by the subagent tool. Target is the child " +
			"turn id, the child session id, or \"all\". A running child is refused unless " +
			"force is true.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"child_turn_id":{"type":"string","description":"Child turn id, child session id, or \"all\"."},
				"force":{"type":"boolean","description":"Cancel a still-running child instead of refusing. Defaults to false."}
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
		// ChildTurnID 是要关闭的子轮次标识、子会话标识或 all。
		ChildTurnID string `json:"child_turn_id"`
		// Force 表示取消仍在运行的子轮次后关闭。
		Force bool `json:"force"`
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
	results, err := t.manager.CloseSubagent(ctx, execution, input.ChildTurnID, input.Force)
	if err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	data, err := json.Marshal(struct {
		// Results 是每个目标子 Agent 的关闭结果。
		Results []SubagentCloseResult `json:"results"`
	}{Results: results})
	if err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: string(data)}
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
