package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
	"github.com/jiawei666/egent/skills"
)

// slashTestClient 是斜杠命令和会话切换测试使用的假 Runtime 客户端。
type slashTestClient struct {
	// sessions 是 ListSessionEntries 返回的会话。
	sessions []domain.Session
	// statuses 是会话的轮次状态，缺省为空闲。
	statuses map[string]runtime.TurnStatus
	// turns 是会话运行中的轮次标识，缺省为空。
	turns map[string]string
	// occupancy 是 SessionOccupancy 返回的占用状态。
	occupancy runtime.SessionOccupancy
	// listErr 是 ListSessionEntries 返回的错误。
	listErr error
	// closedSessions 记录被关闭的会话标识。
	closedSessions []string
	// closeErr 是 CloseSession 返回的错误。
	closeErr error
	// startErr 是 StartTurn 返回的错误。
	startErr error
	// holdErr 是 HoldSession 返回的错误。
	holdErr error
	// heldSessions 记录被持有的会话标识。
	heldSessions []string
	// releasedSessions 记录被释放的会话标识。
	releasedSessions []string
	// snapshot 是 LoadSession 返回的历史快照。
	snapshot runtime.SessionSnapshot
	// manager 为恢复流程提供真实会话订阅。
	manager *runtime.Manager
	// createdSessions 记录懒创建会话的请求。
	createdSessions []runtime.CreateSessionRequest
	// startedTurns 记录实际提交给 Runtime 的首轮请求。
	startedTurns []runtime.StartTurnRequest
	// tree 是 SessionTree 直接返回的会话树；为空时从 sessions 推导。
	tree []runtime.SessionEntry
}

// CreateSession 使用真实 Runtime 创建内存会话并记录请求。
func (c *slashTestClient) CreateSession(
	ctx context.Context,
	request runtime.CreateSessionRequest,
) (domain.Session, error) {
	if c.manager == nil {
		return domain.Session{}, fmt.Errorf("session manager is nil")
	}
	c.createdSessions = append(c.createdSessions, request)
	return c.manager.CreateSession(ctx, request)
}

// SubscribeSession 使用真实 Runtime 创建会话订阅。
func (c *slashTestClient) SubscribeSession(
	ctx context.Context,
	sessionID string,
) (*runtime.SessionSubscription, error) {
	if c.manager == nil {
		return nil, fmt.Errorf("subscription manager is nil")
	}
	return c.manager.SubscribeSession(ctx, sessionID)
}

// ListSessionEntries 返回配置的历史会话及轮次状态。
func (c *slashTestClient) ListSessionEntries(
	context.Context,
	int,
) ([]runtime.SessionEntry, error) {
	if c.listErr != nil {
		return nil, c.listErr
	}
	entries := make([]runtime.SessionEntry, 0, len(c.sessions))
	for _, session := range c.sessions {
		entries = append(entries, runtime.SessionEntry{
			Session: session,
			Status:  c.statuses[session.ID],
			TurnID:  c.turns[session.ID],
		})
	}
	return entries, nil
}

// SessionOccupancy 返回配置的会话占用状态。
func (c *slashTestClient) SessionOccupancy(
	context.Context,
	string,
) (runtime.SessionOccupancy, error) {
	return c.occupancy, nil
}

// CloseSession 记录关闭请求，并把会话从后续列表里移除。
func (c *slashTestClient) CloseSession(_ context.Context, sessionID string) error {
	if c.closeErr != nil {
		return c.closeErr
	}
	c.closedSessions = append(c.closedSessions, sessionID)
	remaining := make([]domain.Session, 0, len(c.sessions))
	for _, session := range c.sessions {
		if session.ID != sessionID {
			remaining = append(remaining, session)
		}
	}
	c.sessions = remaining
	return nil
}

// HoldSession 记录持有请求。
func (c *slashTestClient) HoldSession(_ context.Context, sessionID string) error {
	if c.holdErr != nil {
		return c.holdErr
	}
	c.heldSessions = append(c.heldSessions, sessionID)
	return nil
}

// ReleaseSession 记录释放请求。
func (c *slashTestClient) ReleaseSession(_ context.Context, sessionID string) error {
	c.releasedSessions = append(c.releasedSessions, sessionID)
	return nil
}

// LoadSession 返回配置的历史快照。
func (c *slashTestClient) LoadSession(
	context.Context,
	string,
) (runtime.SessionSnapshot, error) {
	return c.snapshot, nil
}

// SessionTree 返回配置的会话树，或按父子关系从 sessions 推导。
func (c *slashTestClient) SessionTree(
	_ context.Context,
	sessionID string,
) ([]runtime.SessionEntry, error) {
	if c.tree != nil {
		return append([]runtime.SessionEntry(nil), c.tree...), nil
	}
	byID := make(map[string]domain.Session, len(c.sessions))
	for _, session := range c.sessions {
		byID[session.ID] = session
	}
	rootID := sessionID
	visited := map[string]struct{}{}
	for {
		if _, exists := visited[rootID]; exists {
			break
		}
		visited[rootID] = struct{}{}
		session, exists := byID[rootID]
		if !exists || session.ParentSessionID == "" {
			break
		}
		rootID = session.ParentSessionID
	}
	root, exists := byID[rootID]
	if !exists {
		root = domain.Session{
			ID:        rootID,
			Title:     rootID,
			AgentType: domain.AgentTypeMain,
		}
	}
	children := make(map[string][]domain.Session, len(c.sessions))
	for _, session := range c.sessions {
		if session.ParentSessionID == "" {
			continue
		}
		children[session.ParentSessionID] = append(
			children[session.ParentSessionID],
			session,
		)
	}
	entries := make([]runtime.SessionEntry, 0, len(c.sessions)+1)
	walked := map[string]struct{}{}
	var walk func(domain.Session)
	walk = func(session domain.Session) {
		if _, seen := walked[session.ID]; seen {
			return
		}
		walked[session.ID] = struct{}{}
		entries = append(entries, runtime.SessionEntry{Session: session})
		for _, child := range children[session.ID] {
			walk(child)
		}
	}
	walk(root)
	return entries, nil
}

// StartTurn 记录懒创建会话后的首轮请求。
func (c *slashTestClient) StartTurn(
	_ context.Context,
	request runtime.StartTurnRequest,
) (*runtime.TurnHandle, error) {
	if c.startErr != nil {
		return nil, c.startErr
	}
	c.startedTurns = append(c.startedTurns, request)
	return nil, nil
}

// Interject 返回未实现错误；斜杠命令测试不会注入输入。
func (c *slashTestClient) Interject(
	context.Context,
	runtime.InterjectRequest,
) error {
	return fmt.Errorf("not used")
}

// CancelTurn 返回未实现错误；斜杠命令测试不会取消轮次。
func (c *slashTestClient) CancelTurn(context.Context, string) error {
	return fmt.Errorf("not used")
}

// CompactSession 是测试用客户端的固定实现，默认不支持压缩。
func (c *slashTestClient) CompactSession(
	context.Context,
	string,
) (*domain.ContextCompaction, error) {
	return nil, fmt.Errorf("not used")
}

// TestTabOpensSwitcherAndSwitchesSession 验证 Tab 打开会话切换器：列表排除
// 空会话和子会话，当前会话只展示不可选，回车切换后重绘目标会话。
func TestTabOpensSwitcherAndSwitchesSession(t *testing.T) {
	current := testModel(t)
	client := &slashTestClient{
		sessions: []domain.Session{
			{
				ID:         "session-test",
				Title:      "current",
				TurnCount:  2,
				WorkingDir: "/tmp/egent-test",
				UpdatedAt:  time.Now(),
			},
			{
				ID:         "session-empty",
				Title:      "unused",
				WorkingDir: "/tmp/egent-test",
				UpdatedAt:  time.Now(),
			},
			{
				ID:              "session-child",
				Title:           "child",
				TurnCount:       1,
				ParentSessionID: "session-test",
				WorkingDir:      "/tmp/egent-test",
				UpdatedAt:       time.Now(),
			},
			{
				ID:         "session-history",
				Title:      "old work",
				TurnCount:  3,
				WorkingDir: "/work/notes",
				UpdatedAt:  time.Now().Add(-time.Hour),
			},
		},
		statuses: map[string]runtime.TurnStatus{
			"session-history": runtime.TurnRunning,
		},
		turns: map[string]string{"session-history": "turn-history"},
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{
				ID:         "session-history",
				Title:      "old work",
				WorkingDir: "/work/notes",
			},
		},
		manager: runtime.NewManager(),
	}
	current.client = client
	t.Cleanup(current.close)

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if !current.switcherOpen {
		t.Fatal("Tab 没有打开会话切换器")
	}
	if command == nil {
		t.Fatal("打开切换器没有返回加载命令")
	}

	updated, _ = current.Update(command())
	current = updated.(*model)
	if current.switcherLoading {
		t.Fatal("加载完成后切换器仍处于加载状态")
	}
	if len(current.switcherEntries) != 2 {
		t.Fatalf("switcher entries = %#v, want current and history", current.switcherEntries)
	}
	if current.switcherEntries[1].Session.ID != "session-history" {
		t.Fatalf("switcher entries = %#v, want history last", current.switcherEntries)
	}
	// 当前会话只能看不能选，选中项落在唯一可切换的会话上。
	if current.switcherSelectionID != "session-history" {
		t.Fatalf("selection = %q, want session-history", current.switcherSelectionID)
	}
	menu := ansi.Strip(current.switcherView(current.width))
	for _, want := range []string{textSwitcherTitle, "/tmp/egent-test", "/work/notes", "old work", textSwitcherCurrent} {
		if !strings.Contains(menu, want) {
			t.Fatalf("switcher = %q, want %q", menu, want)
		}
	}
	if height := strings.Count(current.View(), "\n") + 1; height > current.height {
		t.Fatalf("View() height = %d, terminal height = %d", height, current.height)
	}

	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil || !current.switcherSwitching {
		t.Fatalf("切换命令 = %v switching = %v, want switching", command, current.switcherSwitching)
	}
	updated, command = current.Update(command())
	current = updated.(*model)
	if current.sessionID != "session-history" || current.sessionTitle != "old work" {
		t.Fatalf(
			"切换后会话 = %q 标题 = %q, want session-history",
			current.sessionID,
			current.sessionTitle,
		)
	}
	if current.switcherOpen {
		t.Fatal("切换成功后切换器应该关闭")
	}
	// 目标会话在运行中：界面沿用列表里的轮次状态，Esc 取消立即生效。
	if !current.running || current.activeTurnID != "turn-history" {
		t.Fatalf(
			"running = %v turn = %q, want running turn-history",
			current.running,
			current.activeTurnID,
		)
	}
	if command == nil {
		t.Fatal("切换后没有继续监听会话事件")
	}
}

// TestSlashMenuArrowSelectionSupportsMultipleCommands 验证菜单按上下键循环切换。
func TestSlashMenuArrowSelectionSupportsMultipleCommands(t *testing.T) {
	current := testModel(t)
	current.slashCommands = []slashCommand{
		{name: "resume", description: "restore"},
		{name: "clear", description: "clear session"},
	}

	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("/"),
	})
	current = updated.(*model)
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyDown})
	current = updated.(*model)
	if current.slashSelection != 1 {
		t.Fatalf("slash selection = %d, want second command", current.slashSelection)
	}
	menu := ansi.Strip(current.slashMenuView(current.width))
	if !strings.Contains(menu, "› /clear") {
		t.Fatalf("slash menu = %q, want selected second command", menu)
	}

	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyUp})
	current = updated.(*model)
	if current.slashSelection != 0 {
		t.Fatalf("slash selection = %d, want first command", current.slashSelection)
	}
}

// TestSlashMenuTabCompletesSelectedCommand 验证 Tab 补全当前高亮命令，
// 保留菜单供回车确认，不直接执行命令。
func TestSlashMenuTabCompletesSelectedCommand(t *testing.T) {
	current := testModel(t)
	current.slashCommands = []slashCommand{
		{name: "resume", description: "restore"},
		{name: "clear", description: "clear session"},
	}

	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("/"),
	})
	current = updated.(*model)
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyDown})
	current = updated.(*model)
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)

	if command != nil {
		t.Fatal("Tab completion executed a command")
	}
	if value := current.composer.Value(); value != "/clear" {
		t.Fatalf("composer value = %q, want completed /clear", value)
	}
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want command menu after completion", current.slashMode)
	}
	if current.slashSelection != 0 {
		t.Fatalf(
			"slash selection = %d, want reselected completed command",
			current.slashSelection,
		)
	}
	menu := ansi.Strip(current.slashMenuView(current.width))
	if !strings.Contains(menu, "› /clear") {
		t.Fatalf("slash menu = %q, want highlighted completed command", menu)
	}
}

// TestSlashMenuSelectedCommandUsesFullRowHighlight 验证命令选中项使用整行
// 底色和强调色，未选中项保持普通弱化样式。
func TestSlashMenuSelectedCommandUsesFullRowHighlight(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.slashCommands = []slashCommand{
		{name: "resume", description: "restore"},
		{name: "clear", description: "clear session"},
	}
	current.composer.SetValue("/")
	current.syncSlashMenu()

	menu := current.slashMenuView(current.width)
	lines := strings.Split(menu, "\n")
	var selected, unselected string
	for _, line := range lines {
		switch {
		case strings.Contains(line, "/resume"):
			selected = line
		case strings.Contains(line, "/clear"):
			unselected = line
		}
	}
	if selected == "" || unselected == "" {
		t.Fatalf("slash menu = %q, want both command rows", menu)
	}
	style := lastSGRBefore(current.theme.menuSelected.Render("x"), "x")
	if style == "" || !strings.Contains(selected, style) {
		t.Fatalf("selected command = %q, want highlight style %q", selected, style)
	}
	if strings.Contains(unselected, style) {
		t.Fatalf("unselected command = %q, want no selection background", unselected)
	}

	indent, _, contentWidth := composerLayout(current.width)
	prefixWidth := min(indent+2, current.width-1)
	menuWidth := max(1, min(contentWidth, current.width-prefixWidth))
	if width := ansi.StringWidth(selected); width != prefixWidth+menuWidth {
		t.Fatalf(
			"selected command width = %d, want full row width %d",
			width,
			prefixWidth+menuWidth,
		)
	}
}

// TestSwitcherArrowSelectionSkipsCurrentSession 验证上下键在可切换会话间移动，
// 并跳过当前会话。
func TestSwitcherArrowSelectionSkipsCurrentSession(t *testing.T) {
	current := testModel(t)
	current.switcherOpen = true
	current.switcherEntries = []runtime.SessionEntry{
		{Session: domain.Session{ID: "session-test", Title: "current", TurnCount: 1}},
		{Session: domain.Session{ID: "session-a", Title: "A", TurnCount: 1}},
		{Session: domain.Session{ID: "session-b", Title: "B", TurnCount: 1}},
	}
	current.ensureSwitcherSelection()
	if current.switcherSelectionID != "session-a" {
		t.Fatalf("selection = %q, want session-a", current.switcherSelectionID)
	}

	current.moveSwitcherSelection(1)
	if current.switcherSelectionID != "session-b" {
		t.Fatalf("selection = %q, want session-b", current.switcherSelectionID)
	}
	// 继续下移会经过顶部的"新建会话"入口，再上移回到最后一个会话。
	current.moveSwitcherSelection(1)
	if current.switcherSelectionID != switcherNewSessionID {
		t.Fatalf("selection = %q, want new session entry", current.switcherSelectionID)
	}
	current.moveSwitcherSelection(-1)
	if current.switcherSelectionID != "session-b" {
		t.Fatalf("selection = %q, want wrap back to session-b", current.switcherSelectionID)
	}

	for _, line := range strings.Split(ansi.Strip(current.switcherView(current.width)), "\n") {
		if strings.Contains(line, "current") && strings.Contains(line, "›") {
			t.Fatalf("switcher line = %q, current session must not be selectable", line)
		}
		if strings.Contains(line, "  B ") && !strings.Contains(line, "›") {
			t.Fatalf("switcher line = %q, want selected session B", line)
		}
	}
}

// TestSwitcherRunningMarkUsesAccent 验证运行中的会话用主题强调色标记，空闲留白。
func TestSwitcherRunningMarkUsesAccent(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	entry := runtime.SessionEntry{
		Session: domain.Session{ID: "session-a", Title: "A", TurnCount: 1},
		Status:  runtime.TurnRunning,
	}
	if got := fmt.Sprint(current.theme.running.GetForeground()); got !=
		current.theme.colors.accent {
		t.Fatalf("running mark color = %q, want theme accent %q", got, current.theme.colors.accent)
	}
	if mark := current.switcherStatus(entry); mark !=
		current.theme.running.Render(textSessionRunningMark) {
		t.Fatalf("mark = %q, want accent-colored dot", mark)
	}
	// 空闲会话不画占位符号。
	if mark := current.switcherStatus(runtime.SessionEntry{
		Session: domain.Session{ID: "session-idle"},
	}); mark != textSessionStatusBlank {
		t.Fatalf("idle mark = %q, want blank status cell", mark)
	}
	// 当前会话整行暗色，也不显示运行状态。
	current.sessionID = "session-a"
	if mark := current.switcherStatus(entry); mark != textSessionStatusBlank {
		t.Fatalf("current mark = %q, want blank status cell", mark)
	}
}

// TestSessionSwitchRebuildsHistoryInFixedViewport 验证切换会话会替换当前
// transcript、关联工具结果，同时保持视口高度固定。
func TestSessionResumeRebuildsHistoryInFixedViewport(t *testing.T) {
	current := testModel(t)
	current.width = 80
	current.height = 18
	current.relayout()
	fixedHeight := current.viewport.Height

	createdAt := time.Now().Add(-time.Hour)
	messages := []domain.Message{
		{
			ID:        "history-user-1",
			TurnID:    "turn-history-1",
			StepSeq:   1,
			Sequence:  1,
			Role:      domain.RoleUser,
			Parts:     []domain.ContentPart{domain.TextPart{Text: "first question"}},
			CreatedAt: createdAt,
		},
		{
			ID:        "history-assistant-1",
			TurnID:    "turn-history-1",
			StepSeq:   1,
			Sequence:  2,
			Role:      domain.RoleAssistant,
			Parts:     []domain.ContentPart{domain.TextPart{Text: "first answer"}},
			CreatedAt: createdAt.Add(time.Second),
		},
		{
			ID:        "history-user-2",
			TurnID:    "turn-history-2",
			StepSeq:   1,
			Sequence:  3,
			Role:      domain.RoleUser,
			Parts:     []domain.ContentPart{domain.TextPart{Text: "second question"}},
			CreatedAt: createdAt.Add(2 * time.Second),
		},
		{
			ID:       "history-assistant-2",
			TurnID:   "turn-history-2",
			StepSeq:  1,
			Sequence: 4,
			Role:     domain.RoleAssistant,
			Parts: []domain.ContentPart{
				domain.TextPart{Text: "checking"},
				domain.ToolCallPart{
					CallID:    "call-read",
					Name:      "read",
					Arguments: json.RawMessage(`{"path":"main.go"}`),
				},
			},
			CreatedAt: createdAt.Add(3 * time.Second),
		},
		{
			ID:       "history-tool",
			TurnID:   "turn-history-2",
			StepSeq:  1,
			Sequence: 5,
			Role:     domain.RoleTool,
			Parts: []domain.ContentPart{
				domain.ToolResultPart{
					CallID:  "call-read",
					Content: "package main",
				},
			},
			CreatedAt: createdAt.Add(4 * time.Second),
		},
		{
			ID:        "history-assistant-3",
			TurnID:    "turn-history-2",
			StepSeq:   2,
			Sequence:  6,
			Role:      domain.RoleAssistant,
			Parts:     []domain.ContentPart{domain.TextPart{Text: "finished"}},
			CreatedAt: createdAt.Add(5 * time.Second),
		},
	}

	manager := runtime.NewManager()
	subscription, err := manager.SubscribeSession(
		context.Background(),
		"session-resumed",
	)
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}
	t.Cleanup(current.close)

	updated, command := current.Update(sessionResumedMessage{
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{
				ID:        "session-resumed",
				Title:     "History",
				AgentType: domain.AgentTypeSub,
			},
			Messages: messages,
		},
		subscription: subscription,
	})
	current = updated.(*model)
	if command == nil {
		t.Fatal("resumed session did not restart event waiting")
	}
	if current.sessionID != "session-resumed" ||
		current.sessionTitle != "History" {
		t.Fatalf(
			"session = %q title = %q, want resumed session",
			current.sessionID,
			current.sessionTitle,
		)
	}
	if current.agentType != domain.AgentTypeSub {
		t.Fatalf("agent type = %q, want sub", current.agentType)
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want closed after resume", current.slashMode)
	}
	if current.viewport.Height != fixedHeight {
		t.Fatalf(
			"viewport height = %d, want fixed height %d",
			current.viewport.Height,
			fixedHeight,
		)
	}
	if current.viewport.TotalLineCount() <= current.viewport.Height {
		t.Fatalf(
			"history lines = %d, want scrollable content beyond %d",
			current.viewport.TotalLineCount(),
			current.viewport.Height,
		)
	}
	if height := strings.Count(current.View(), "\n") + 1; height > current.height {
		t.Fatalf("View() height = %d, terminal height = %d", height, current.height)
	}

	transcript := plainTranscript(current)
	for _, want := range []string{
		"first question",
		"first answer",
		"second question",
		"checking",
		"finished",
	} {
		if !strings.Contains(transcript, want) {
			t.Fatalf("transcript = %q, missing %q", transcript, want)
		}
	}

	var readBlock *block
	for _, candidate := range current.blocks {
		if candidate.kind == blockTool && candidate.toolName == "read" {
			readBlock = candidate
		}
	}
	if readBlock == nil || readBlock.toolResult == nil ||
		readBlock.toolResult.Content != "package main" {
		t.Fatalf("read block = %#v, want restored tool result", readBlock)
	}
}

// TestClearSessionResetsAgentAfterSubagentResume 验证从子会话切回新会话时恢复
// 默认 Agent，不会把新会话继续绑定到子 Agent。
func TestClearSessionResetsAgentAfterSubagentResume(t *testing.T) {
	current := testModel(t)
	current.agentType = domain.AgentTypeSub

	current.startNewSession()

	if current.agentType != domain.AgentTypeMain {
		t.Fatalf("agent type = %q, want default main", current.agentType)
	}
}

// TestStaleSessionMessagesAreIgnored 验证切换会话后旧订阅消息不会污染新会话。
func TestStaleSessionMessagesAreIgnored(t *testing.T) {
	current := testModel(t)
	generation := current.eventGeneration

	updated, _ := current.Update(sessionEventMessage{
		generation: generation - 1,
		events: []runtime.SessionEvent{
			sessionEvent("turn-stale", 0, domain.TurnEvent{
				Type: domain.EventTurnStarted,
			}),
		},
	})
	current = updated.(*model)
	if current.running {
		t.Fatal("stale session event started a turn")
	}

	updated, _ = current.Update(sessionClosedMessage{
		generation: generation - 1,
	})
	current = updated.(*model)
	if current.sessionClosed {
		t.Fatal("stale session close marked current subscription closed")
	}
}

// TestSlashClearStartsFreshLazySession 验证 /clear 关闭当前订阅、清空会话状态和
// transcript，回到下次提交才创建会话的初始状态。
func TestSlashClearStartsFreshLazySession(t *testing.T) {
	manager := newTUITestManager(t)
	session, err := manager.CreateSession(
		context.Background(),
		runtime.CreateSessionRequest{
			Title:     "old work",
			AgentType: domain.AgentTypeMain,
		},
	)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	subscription, err := manager.SubscribeSession(context.Background(), session.ID)
	if err != nil {
		t.Fatalf("subscribe session: %v", err)
	}

	current := testModel(t)
	current.sessionID = session.ID
	current.sessionTitle = "old work"
	current.sessionReady = true
	current.subscription = subscription
	current.events = subscription.Events()
	current.contextUsedTokens = 42_000
	current.inputHistory = []string{"旧输入"}
	current.addUserBlock("旧会话内容", "")

	current.composer.SetValue("/clear")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)

	// `/clear` 会释放旧会话的持有，因此带一条异步命令。
	if command == nil {
		t.Fatal("/clear 应释放旧会话的持有")
	}
	message, ok := command().(sessionHoldMessage)
	if !ok || message.hold || message.sessionID != session.ID {
		t.Fatalf("command message = %#v, want release of %s", message, session.ID)
	}
	if current.sessionID != "" || current.sessionReady {
		t.Fatalf(
			"session = %q ready = %t, want empty lazy session",
			current.sessionID,
			current.sessionReady,
		)
	}
	if current.sessionTitle != textNewSession {
		t.Fatalf(
			"session title = %q, want %q",
			current.sessionTitle,
			textNewSession,
		)
	}
	if current.subscription != nil || current.events != nil {
		t.Fatal("new session kept the old subscription")
	}
	if err := subscription.Err(); err != nil {
		t.Fatalf("old subscription close err = %v, want nil", err)
	}
	if len(current.blocks) != 0 {
		t.Fatalf("blocks = %d, want cleared transcript", len(current.blocks))
	}
	if current.contextUsedTokens != 0 {
		t.Fatalf("context tokens = %d, want reset", current.contextUsedTokens)
	}
	if len(current.inputHistory) != 0 {
		t.Fatalf("input history = %#v, want cleared", current.inputHistory)
	}
	if value := current.composer.Value(); value != "" {
		t.Fatalf("composer value = %q, want reset", value)
	}
	if transcript := ansi.Strip(current.transcriptView()); strings.Contains(
		transcript,
		"旧会话内容",
	) {
		t.Fatalf("transcript = %q, want old blocks removed", transcript)
	}
}

// TestSlashClearBlockedWhileRunning 验证运行中的轮次不会被 /clear 中断。
func TestSlashClearBlockedWhileRunning(t *testing.T) {
	current := testModel(t)
	current.sessionID = "session-running"
	current.running = true
	current.composer.SetValue("/clear")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)

	if command != nil {
		t.Fatalf("blocked new command = %v, want no command", command)
	}
	if current.sessionID != "session-running" || !current.running {
		t.Fatalf(
			"session = %q running = %t, want running session kept",
			current.sessionID,
			current.running,
		)
	}
	if transcript := ansi.Strip(current.transcriptView()); !strings.Contains(
		transcript,
		textSlashClearBusy,
	) {
		t.Fatalf("transcript = %q, want busy notice", transcript)
	}
}

// TestSlashCommandsMarkedUnavailableWhileRunning 验证轮次运行中命令菜单把
// 不可用命令标记为运行中不可用，并且不显示选中高亮。
func TestSlashCommandsMarkedUnavailableWhileRunning(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.composer.SetValue("/")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	menu := ansi.Strip(current.slashMenuView(current.width))
	for _, command := range current.slashCommands {
		if command.allowRunning {
			// 可运行命令不带运行中不可用标记，但只有选中项前面有高亮箭头。
			want := "/" + command.name + "  " + command.description
			if !strings.Contains(menu, want) {
				t.Fatalf("slash menu = %q, want runnable command %q", menu, want)
			}
			if strings.Contains(menu, want+" "+textSlashCommandBusySuffix) {
				t.Fatalf("slash menu = %q, %q 不应带运行中不可用标记", menu, want)
			}
			continue
		}
		want := "/" + command.name + "  " + command.description +
			" " + textSlashCommandBusySuffix
		if !strings.Contains(menu, want) {
			t.Fatalf("slash menu = %q, want %q", menu, want)
		}
	}
	if count := strings.Count(menu, "› /"); count != 1 {
		t.Fatalf("slash menu = %q, dimmed selection count = %d, want 1", menu, count)
	}
	if !strings.Contains(menu, textSlashCommandsHint) {
		t.Fatalf("slash menu = %q, want normal hint", menu)
	}
}

// TestSlashCommandsAvailableWhenIdle 验证空闲时命令菜单不出现不可用标记，
// 并保持默认选中第一项。
func TestSlashCommandsAvailableWhenIdle(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("/")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	menu := ansi.Strip(current.slashMenuView(current.width))
	if strings.Contains(menu, textSlashCommandBusySuffix) {
		t.Fatalf("slash menu = %q, want no unavailable marker", menu)
	}
	if !strings.Contains(menu, "› /"+current.slashCommands[0].name) {
		t.Fatalf("slash menu = %q, want first command highlighted", menu)
	}
	if !strings.Contains(menu, textSlashCommandsHint) {
		t.Fatalf("slash menu = %q, want default hint", menu)
	}
}

// TestSlashSelectionSkipsUnavailableCommands 验证运行中默认选中项和上下键
// 都会跳过不可用命令，只停在允许运行中执行的命令上。
func TestSlashSelectionSkipsUnavailableCommands(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.slashCommands = []slashCommand{
		{name: "clear", description: "clear session", busyNotice: textSlashClearBusy},
		{name: "demo", description: "safe demo", allowRunning: true},
	}
	current.composer.SetValue("/")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	if current.slashSelection != 1 {
		t.Fatalf(
			"slash selection = %d, want the running-safe command",
			current.slashSelection,
		)
	}
	current.moveSlashSelection(1)
	if current.slashSelection != 1 {
		t.Fatalf(
			"slash selection = %d after wrap, want running-safe command kept",
			current.slashSelection,
		)
	}
	current.moveSlashSelection(-1)
	if current.slashSelection != 1 {
		t.Fatalf(
			"slash selection = %d after reverse wrap, want running-safe command kept",
			current.slashSelection,
		)
	}
	menu := ansi.Strip(current.slashMenuView(current.width))
	if !strings.Contains(menu, "› /demo") {
		t.Fatalf("slash menu = %q, want running-safe command highlighted", menu)
	}
	if !strings.Contains(
		menu,
		"/clear  clear session "+textSlashCommandBusySuffix,
	) {
		t.Fatalf("slash menu = %q, want unavailable command marked", menu)
	}
}

// TestSlashUnavailableCommandShowsOwnNotice 验证运行中执行不可用命令会给出
// 该命令自己的提示，且不切换会话。
func TestSlashUnavailableCommandShowsOwnNotice(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.sessionID = "session-running"
	current.composer.SetValue("/compact")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)

	if command != nil {
		t.Fatalf("blocked compact command = %v, want no command", command)
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want menu closed after notice", current.slashMode)
	}
	if current.sessionID != "session-running" {
		t.Fatalf("session = %q, want running session kept", current.sessionID)
	}
	if transcript := ansi.Strip(current.transcriptView()); !strings.Contains(
		transcript,
		textSlashCompactBusy,
	) {
		t.Fatalf("transcript = %q, want compact busy notice", transcript)
	}
}

// TestSlashSubagentListsMainAndChildSessions 验证 /subagent 列出根主会话和
// 挂载在根会话下的全部子代理会话。
func TestSlashSubagentListsMainAndChildSessions(t *testing.T) {
	client := &slashTestClient{
		sessions: []domain.Session{
			{
				ID:        "session-test",
				Title:     "current",
				AgentType: domain.AgentTypeMain,
				TurnCount: 3,
			},
			{
				ID:              "child-a",
				Title:           "sub_read login",
				AgentType:       domain.AgentTypeSub,
				TurnCount:       1,
				ParentSessionID: "session-test",
			},
			{
				ID:              "child-b",
				Title:           "sub_other session",
				AgentType:       domain.AgentTypeSub,
				TurnCount:       1,
				ParentSessionID: "other-session",
			},
			{ID: "unrelated", Title: "old work", TurnCount: 2},
		},
	}
	current := testModel(t)
	current.client = client

	current.composer.SetValue("/subagent")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("/subagent returned nil load command")
	}
	if current.slashMode != slashMenuSubagentsLoading {
		t.Fatalf("slash mode = %d, want subagents loading", current.slashMode)
	}

	updated, _ = current.Update(command())
	current = updated.(*model)
	if current.slashMode != slashMenuSubagents {
		t.Fatalf("slash mode = %d, want subagents list", current.slashMode)
	}
	if len(current.sessionChoices) != 2 ||
		current.sessionChoices[0].Session.ID != "session-test" ||
		current.sessionChoices[1].Session.ID != "child-a" {
		t.Fatalf(
			"subagent choices = %#v, want main and its child",
			current.sessionChoices,
		)
	}
	menu := ansi.Strip(current.slashMenuView(current.width))
	for _, want := range []string{
		textSlashSubagentTitle,
		"current",
		"sub_read login",
		textSlashSubagentMain,
	} {
		if !strings.Contains(menu, want) {
			t.Fatalf("subagent menu = %q, want %q", menu, want)
		}
	}
}

// TestSlashSubagentMenuShowsRunningState 验证子代理行用实心圆点标记运行中的会话。
func TestSlashSubagentMenuShowsRunningState(t *testing.T) {
	current := testModel(t)
	current.slashMode = slashMenuSubagents
	current.sessionChoices = []runtime.SessionEntry{
		{Session: domain.Session{
			ID:        "session-test",
			Title:     "main task",
			AgentType: domain.AgentTypeMain,
		}},
		{
			Session: domain.Session{
				ID:              "child-a",
				Title:           "sub_working",
				AgentType:       domain.AgentTypeSub,
				ParentSessionID: "session-test",
			},
			Status: runtime.TurnRunning,
		},
	}

	menu := ansi.Strip(current.slashMenuView(current.width))
	if !strings.Contains(menu, textSessionRunningMark) ||
		!strings.Contains(menu, textSlashSubagentRunning) {
		t.Fatalf("subagent menu = %q, want running mark and label", menu)
	}
	if strings.Contains(menu, "○") || strings.Contains(menu, "●") {
		t.Fatalf("subagent menu = %q, want no circle marks", menu)
	}

	indent, _, contentWidth := composerLayout(current.width)
	prefixWidth := min(indent+2, current.width-1)
	menuWidth := max(1, min(contentWidth, current.width-prefixWidth))
	for _, line := range strings.Split(current.slashMenuView(current.width), "\n") {
		if !strings.Contains(ansi.Strip(line), "›") {
			continue
		}
		if width := ansi.StringWidth(line); width != prefixWidth+menuWidth {
			t.Fatalf(
				"selected subagent row width = %d, want %d",
				width,
				prefixWidth+menuWidth,
			)
		}
	}
}

// TestSlashSubagentFromChildShowsMain 验证从子代理会话打开列表仍能看到主会话。
func TestSlashSubagentFromChildShowsMain(t *testing.T) {
	client := &slashTestClient{
		tree: []runtime.SessionEntry{
			{Session: domain.Session{
				ID:        "session-main",
				Title:     "main task",
				AgentType: domain.AgentTypeMain,
			}},
			{Session: domain.Session{
				ID:              "child-a",
				Title:           "sub_work",
				AgentType:       domain.AgentTypeSub,
				ParentSessionID: "session-main",
			}},
		},
	}
	current := testModel(t)
	current.sessionID = "child-a"
	current.agentType = domain.AgentTypeSub
	current.client = client

	current.composer.SetValue("/subagent")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("/subagent returned nil load command")
	}
	updated, _ = current.Update(command())
	current = updated.(*model)
	if len(current.sessionChoices) != 2 ||
		current.sessionChoices[0].Session.ID != "session-main" {
		t.Fatalf(
			"subagent choices = %#v, want main first",
			current.sessionChoices,
		)
	}
	menu := ansi.Strip(current.slashMenuView(current.width))
	if !strings.Contains(menu, "main task") {
		t.Fatalf("subagent menu = %q, want main session", menu)
	}
}

// TestSwitcherFiltersSubagentAndEmptySessions 验证切换器只列顶层且有内容的会话。
func TestSwitcherFiltersSubagentAndEmptySessions(t *testing.T) {
	client := &slashTestClient{
		sessions: []domain.Session{
			{
				ID:              "child-a",
				Title:           "sub_read login",
				AgentType:       domain.AgentTypeSub,
				TurnCount:       1,
				ParentSessionID: "session-test",
			},
			{ID: "session-empty", Title: "unused"},
			{ID: "normal", Title: "old work", TurnCount: 2},
		},
	}
	current := testModel(t)
	current.client = client

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyTab})
	current = updated.(*model)
	if command == nil {
		t.Fatal("Tab 没有返回加载命令")
	}
	updated, _ = current.Update(command())
	current = updated.(*model)
	if len(current.switcherEntries) != 1 ||
		current.switcherEntries[0].Session.ID != "normal" {
		t.Fatalf(
			"switcher entries = %#v, want 子会话与空会话被过滤",
			current.switcherEntries,
		)
	}
	if current.switcherSelectionID != "normal" {
		t.Fatalf("selection = %q, want normal", current.switcherSelectionID)
	}
}

// TestSlashSubagentResumesChildSession 验证 /subagent 列表可以选中并进入
// 子代理会话。
func TestSlashSubagentResumesChildSession(t *testing.T) {
	client := &slashTestClient{
		sessions: []domain.Session{
			{
				ID:              "child-a",
				Title:           "sub_read login",
				AgentType:       domain.AgentTypeSub,
				TurnCount:       1,
				ParentSessionID: "session-test",
			},
		},
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{
				ID:    "child-a",
				Title: "sub_read login",
			},
			Messages: []domain.Message{
				{
					ID:        "child-message",
					Role:      domain.RoleUser,
					Parts:     []domain.ContentPart{domain.TextPart{Text: "child question"}},
					CreatedAt: time.Now(),
				},
			},
		},
		manager: runtime.NewManager(),
	}
	current := testModel(t)
	current.client = client
	t.Cleanup(current.close)

	current.composer.SetValue("/subagent")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("/subagent returned nil load command")
	}
	updated, _ = current.Update(command())
	current = updated.(*model)
	if len(current.sessionChoices) != 2 {
		t.Fatalf(
			"subagent choices = %#v, want main and child",
			current.sessionChoices,
		)
	}
	// 根主会话排在第一行，向下移动到子会话后再进入。
	if !current.moveSlashSelection(1) {
		t.Fatal("moveSlashSelection() = false, want movable subagent list")
	}

	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil || current.slashMode != slashMenuResuming {
		t.Fatalf(
			"subagent enter command = %v mode = %d, want resuming",
			command,
			current.slashMode,
		)
	}
	updated, _ = current.Update(command())
	current = updated.(*model)
	if current.sessionID != "child-a" {
		t.Fatalf("session = %q, want child session", current.sessionID)
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want closed after resume", current.slashMode)
	}
	if transcript := plainTranscript(current); !strings.Contains(transcript, "child question") {
		t.Fatalf("transcript = %q, want child history", transcript)
	}
}

// TestSlashMenuListsSkillsAndCommands 验证 / 菜单同时列出系统命令和技能分组。
func TestSlashMenuListsSkillsAndCommands(t *testing.T) {
	current := testModel(t)
	current.skillChoices = []skills.Skill{
		{Name: "egent-npm-release", Description: "Release egent to npm."},
		{Name: "egent-langfuse-debugging", Description: "Debug with Langfuse."},
	}

	current.composer.SetValue("/")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want command menu", current.slashMode)
	}
	menu := ansi.Strip(current.slashMenuView(current.width))
	for _, want := range []string{
		textSlashGroupSystem,
		textSlashGroupSkill,
		"/clear",
		"/compact",
		"egent-npm-release",
		"Release egent to npm.",
		"egent-langfuse-debugging",
		textSlashCommandsHint,
	} {
		if !strings.Contains(menu, want) {
			t.Fatalf("menu = %q, want %q", menu, want)
		}
	}
}

// TestSlashMenuFiltersSkillsBySubstring 验证技能按子串匹配，只键入名字片段也能找到。
func TestSlashMenuFiltersSkillsBySubstring(t *testing.T) {
	current := testModel(t)
	current.skillChoices = []skills.Skill{
		{Name: "egent-npm-release", Description: "Release egent to npm."},
		{Name: "egent-langfuse-debugging", Description: "Debug with Langfuse."},
	}

	current.composer.SetValue("/langfuse")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	matches := current.matchingSlashCommands()
	if len(matches) != 1 || matches[0].name != "egent-langfuse-debugging" {
		t.Fatalf("matches = %v, want only the langfuse skill", matches)
	}
}

// TestSlashMenuInsertsSkillName 验证回车把选中的技能以 /name 填入输入框而不直接提交。
func TestSlashMenuInsertsSkillName(t *testing.T) {
	current := testModel(t)
	current.skillChoices = []skills.Skill{
		{Name: "egent-npm-release", Description: "Release egent to npm."},
	}

	current.composer.SetValue("/npm")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	if matches := current.matchingSlashCommands(); len(matches) != 1 {
		t.Fatalf("matches = %v, want only the release skill", matches)
	}

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command != nil {
		t.Fatalf("selecting a skill must not start a turn")
	}
	if got := current.composer.Value(); got != "/egent-npm-release " {
		t.Fatalf("composer = %q, want the skill reference", got)
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden", current.slashMode)
	}
}

// TestSlashMenuUnknownCommandSubmitsNormally 验证没有匹配命令时不拦截回车。
func TestSlashMenuUnknownCommandSubmitsNormally(t *testing.T) {
	current := testModel(t)
	current.skillChoices = []skills.Skill{{Name: "egent-npm-release"}}

	current.composer.SetValue("/nothing")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden", current.slashMode)
	}

	// 含空白的输入不再算命令引用，菜单同样不出现。
	current.composer.SetValue("/clear 现在")
	current.syncSlashMenu()
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden", current.slashMode)
	}
}

// TestSlashMenuEscapeClearsInput 验证 Esc 关闭命令菜单并清空输入。
func TestSlashMenuEscapeClearsInput(t *testing.T) {
	current := testModel(t)
	current.skillChoices = []skills.Skill{{Name: "egent-npm-release"}}

	current.composer.SetValue("/")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyEsc})
	current = updated.(*model)
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slash mode = %d, want hidden", current.slashMode)
	}
	if got := current.composer.Value(); got != "" {
		t.Fatalf("composer = %q, want empty", got)
	}
}

// TestSubmitBlockedWhileMCPLoading 验证 MCP 加载完成前不能启动轮次。
func TestSubmitBlockedWhileMCPLoading(t *testing.T) {
	current := testModel(t)
	current.mcpLoading = true

	current.composer.SetValue("先跑一轮")
	current.composer.CursorEnd()
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)

	if command != nil {
		t.Fatalf("submit returned a command while MCP is loading")
	}
	if current.running || current.starting {
		t.Fatalf("running = %t starting = %t, want both false", current.running, current.starting)
	}
	if current.findBlock("notice:mcp-loading") == nil {
		t.Fatalf("expected an MCP loading notice")
	}
	if got := current.composer.Value(); got != "先跑一轮" {
		t.Fatalf("composer = %q, want the draft preserved", got)
	}
}

// TestMCPLoadedUnblocksSubmit 验证加载结果送达后可以正常启动轮次。
func TestMCPLoadedUnblocksSubmit(t *testing.T) {
	client := &slashTestClient{manager: newTUITestManager(t)}
	current := testModel(t)
	current.client = client
	current.mcpLoading = true
	current.composer.SetValue("先跑一轮")
	current.composer.CursorEnd()

	// 加载中先被拦一次。
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command != nil {
		t.Fatalf("submit returned a command while MCP is loading")
	}

	// 投递加载结果后解除限制。
	updated, _ = current.Update(mcpLoadedMessage{result: MCPLoadResult{
		ReadyServers: 1,
		Tools:        25,
	}})
	current = updated.(*model)
	if current.mcpLoading {
		t.Fatalf("mcp loading flag was not cleared")
	}
	// 可以正常提交，且 MCP 就绪信息落到了欢迎页数据里。
	current.composer.SetValue("再试一次")
	current.composer.CursorEnd()
	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatalf("submit returned no command after MCP was ready")
	}
	if !current.running {
		t.Fatalf("running = false, want a started turn")
	}
	if current.mcpReadyServers != 1 || current.mcpTools != 25 {
		t.Fatalf(
			"mcp status = %d servers / %d tools, want 1 / 25",
			current.mcpReadyServers,
			current.mcpTools,
		)
	}
}

// TestSlashMenuAllowsTypingToFilter 验证命令菜单打开时仍可继续打字过滤。
func TestSlashMenuAllowsTypingToFilter(t *testing.T) {
	current := testModel(t)
	current.skillChoices = []skills.Skill{
		{Name: "egent-npm-release", Description: "Release egent to npm."},
		{Name: "egent-langfuse-debugging", Description: "Debug with Langfuse."},
	}

	current.composer.SetValue("/")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want command menu", current.slashMode)
	}

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("lang")})
	current = updated.(*model)

	if got := current.composer.Value(); got != "/lang" {
		t.Fatalf("composer = %q, want the typed filter", got)
	}
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want command menu still open", current.slashMode)
	}
	matches := current.matchingSlashCommands()
	if len(matches) != 1 || matches[0].name != "egent-langfuse-debugging" {
		t.Fatalf("matches = %v, want the langfuse skill", matches)
	}

	// 回车把过滤后的唯一项填入输入框。
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if got := current.composer.Value(); got != "/egent-langfuse-debugging " {
		t.Fatalf("composer = %q, want the completed skill", got)
	}
}

// TestSessionSelectorSwallowsTyping 验证会话选择器仍然拦截普通输入。
func TestSessionSelectorSwallowsTyping(t *testing.T) {
	current := testModel(t)
	current.slashMode = slashMenuSubagents
	current.sessionChoices = []runtime.SessionEntry{
		{Session: domain.Session{ID: "a", Title: "one", TurnCount: 1}},
	}

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	current = updated.(*model)

	if got := current.composer.Value(); got != "" {
		t.Fatalf("composer = %q, want the selector to swallow typing", got)
	}
}

// TestSwitcherSwallowsTyping 验证会话切换器打开时按键不落到输入框。
func TestSwitcherSwallowsTyping(t *testing.T) {
	current := testModel(t)
	current.switcherOpen = true
	current.switcherEntries = []runtime.SessionEntry{
		{Session: domain.Session{ID: "a", Title: "one", TurnCount: 1}},
	}

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	current = updated.(*model)

	if got := current.composer.Value(); got != "" {
		t.Fatalf("composer = %q, want the switcher to swallow typing", got)
	}
	if !current.switcherOpen {
		t.Fatal("普通按键不应关闭切换器")
	}
}

// TestSlashCompactRunsCompactionInsteadOfSubmitting 验证 /compact 触发压缩命令，
// 不会把命令文本当作消息提交。
func TestSlashCompactRunsCompactionInsteadOfSubmitting(t *testing.T) {
	client := &slashTestClient{}
	current := testModel(t)
	current.client = client

	current.composer.SetValue("/comp")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	if current.slashMode != slashMenuCommands {
		t.Fatalf("slash mode = %d, want command menu", current.slashMode)
	}

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("expected a compaction command")
	}
	if current.running || current.starting {
		t.Fatal("/compact must not start a turn")
	}
	if current.findBlock("notice:compact") == nil {
		t.Fatal("expected a compaction notice")
	}

	message, ok := command().(compactionDoneMessage)
	if !ok {
		t.Fatalf("command message = %T, want compactionDoneMessage", command())
	}
	if message.err == nil {
		t.Fatal("expected the test client error to surface")
	}
}

// TestSlashCompactWithoutSessionShowsNotice 验证没有会话时直接提示无历史可压缩。
func TestSlashCompactWithoutSessionShowsNotice(t *testing.T) {
	current := testModel(t)
	current.sessionID = ""

	current.composer.SetValue("/compact")
	current.composer.CursorEnd()
	current.syncSlashMenu()

	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command != nil {
		t.Fatal("compacting without a session must not run a command")
	}
	block := current.findBlock("notice:compact")
	if block == nil {
		t.Fatal("expected a compaction notice")
	}
	if block.text != textSlashCompactNoHistory {
		t.Fatalf("notice = %q, want %q", block.text, textSlashCompactNoHistory)
	}
}

// TestCompactionDoneRendersResult 验证压缩结果提示包含前后 token 对比。
func TestCompactionDoneRendersResult(t *testing.T) {
	current := testModel(t)

	updated, _ := current.Update(compactionDoneMessage{
		compaction: &domain.ContextCompaction{
			ShadowedMessageIDs: []string{"a", "b"},
			BeforeTokens:       9_000,
			AfterTokens:        1_200,
		},
	})
	current = updated.(*model)

	block := current.findBlock("notice:compact")
	if block == nil {
		t.Fatal("expected a compaction notice")
	}
	want := fmt.Sprintf(textSlashCompactDone, 2, 9_000, 1_200)
	if block.text != want {
		t.Fatalf("notice = %q, want %q", block.text, want)
	}
}

// TestSlashCompactNoticeMovesToBottom 验证旧的状态提示滚出视口后，
// 再次压缩会把提示追加到 transcript 末尾，而不是改写历史里的旧块。
func TestSlashCompactNoticeMovesToBottom(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.sessionID = "session-test"

	current.addNotice("压缩失败：not used", "notice:compact")
	for index := 0; index < 5; index++ {
		current.addBlock(&block{
			key:  fmt.Sprintf("user:%d", index),
			kind: blockUser,
			text: "后续消息",
		})
	}

	current.composer.SetValue("/compact")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)

	block := current.findBlock("notice:compact")
	if block == nil {
		t.Fatal("expected a compaction notice")
	}
	if last := current.blocks[len(current.blocks)-1]; last != block {
		t.Fatal("compaction notice must be appended at the end of the transcript")
	}
	if block.text != textSlashCompactRunning {
		t.Fatalf("notice = %q, want %q", block.text, textSlashCompactRunning)
	}
}
