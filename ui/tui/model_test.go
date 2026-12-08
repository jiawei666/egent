package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
	"github.com/muesli/termenv"
)

// testModel 创建不依赖真实终端和 Runtime 的界面模型。
func testModel(t *testing.T) *model {
	t.Helper()
	current := newModel(
		context.Background(),
		nil,
		domain.Session{ID: "session-test"},
		nil,
		Options{
			AgentType:        domain.AgentTypeMain,
			ModelName:        "test-model",
			ContextWindow:    128_000,
			WorkingDirectory: "/tmp/egent-test",
		},
	)
	current.width = 96
	current.height = 32
	current.ready = true
	current.writeClipboard = func(string) error { return nil }
	current.composer.Focus()
	current.relayout()
	return current
}

// sessionEvent 构造一条指定轮次事件。
func sessionEvent(
	turnID string,
	stepIndex int,
	event domain.TurnEvent,
) runtime.SessionEvent {
	return runtime.SessionEvent{
		SessionID: "session-test",
		Info: runtime.TurnInfo{
			SessionID: "session-test",
			TurnID:    turnID,
		},
		Event: event,
	}
}

// wantProgressBar 按「整格填充 + 空格」的规则拼出期望的进度条文本。
//
// 格数随宽度变化，测试用同一套规则算期望值，具体格数仍由
// contextBarCellsFor 决定。
func wantProgressBar(cells int, percent int) string {
	filled := min(cells, (percent*cells+50)/100)
	if percent > 0 && filled == 0 {
		filled = 1
	}
	return strings.Repeat(contextBarFilled, filled) +
		strings.Repeat(contextBarEmpty, max(0, cells-filled))
}

// runningStatusMark 把轮次开始时间固定在若干秒之前，并返回状态行里的耗时文本。
//
// 运行中的状态行已经不再印「working」，耗时是唯一稳定可断言的文案，这里把它
// 固定成整秒，避免断言随测试执行时间漂移。
func runningStatusMark(current *model, elapsed time.Duration) string {
	current.startedAt = time.Now().Add(-elapsed)
	current.relayout()
	return formatElapsedShort(elapsed)
}

// plainTranscript 返回去除 ANSI 样式后的 transcript。
func plainTranscript(current *model) string {
	return ansi.Strip(current.transcriptView())
}

// compactionResult 从命令里取出压缩结果消息。
//
// /compact 返回的命令可能是一个批量命令（压缩调用加上状态动画心跳），
// 这里展开批量命令，返回其中唯一的结果消息。
func compactionResult(t *testing.T, command tea.Cmd) compactionDoneMessage {
	t.Helper()
	if command == nil {
		t.Fatal("compact command returned nil")
	}
	return firstCompactionMessage(t, command())
}

// firstCompactionMessage 在批量命令结果里递归查找压缩结果消息。
func firstCompactionMessage(t *testing.T, message tea.Msg) compactionDoneMessage {
	t.Helper()
	switch typed := message.(type) {
	case compactionDoneMessage:
		return typed
	case tea.BatchMsg:
		for _, next := range typed {
			if next == nil {
				continue
			}
			if found, ok := next().(compactionDoneMessage); ok {
				return found
			}
		}
	}
	t.Fatalf("command message = %T, want compactionDoneMessage", message)
	return compactionDoneMessage{}
}

// TestReasoningSummaryStaysOnRunningStatusLine 验证推理摘要不进入 transcript，
// 而是与输入框上方的运行状态显示在同一行。
func TestReasoningSummaryStaysOnRunningStatusLine(t *testing.T) {
	current := testModel(t)
	summary := strings.Join([]string{
		"- Inspecting the repository",
		"- Reading the renderer",
		"- Updating the layout",
		"- Running the tests",
		"- Verifying the build",
	}, "\n")
	current.handleSessionEvent(sessionEvent(
		"turn-1",
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnStarted,
			OccurredAt: time.Now(),
		},
	))
	current.handleSessionEvent(sessionEvent(
		"turn-1",
		1,
		domain.TurnEvent{
			Type: domain.EventModelDelta,
			Delta: &domain.LLMDelta{
				Reasoning:        "private raw reasoning",
				ReasoningSummary: summary,
			},
		},
	))

	transcript := plainTranscript(current)
	for _, hidden := range []string{
		"private raw reasoning",
		"Inspecting the repository",
		"Verifying the build",
		"思考中",
		"思路",
	} {
		if strings.Contains(transcript, hidden) {
			t.Fatalf("transcript contains hidden reasoning text %q", hidden)
		}
	}
	mark := runningStatusMark(current, 3*time.Second)
	status := ansi.Strip(current.statusView())
	if !strings.Contains(status, mark) {
		t.Fatalf("status view = %q, want running status with elapsed %q", status, mark)
	}
	// 思考内容不进状态行：乱码动画加耗时就够了。
	if strings.Contains(status, "Verifying the build") {
		t.Fatalf("status view = %q, want reasoning summary hidden", status)
	}
	if strings.Contains(status, "private raw reasoning") {
		t.Fatalf("status view contains raw reasoning: %q", status)
	}
	if strings.Contains(status, "\n") {
		t.Fatalf("status view spans multiple lines: %q", status)
	}
}

// TestReasoningFallsBackToStatusLineWithoutSummary 验证没有推理摘要时，状态行
// 展示原始思考的最新一行，且思考内容不进入 transcript。
func TestReasoningFallsBackToStatusLineWithoutSummary(t *testing.T) {
	current := testModel(t)
	turnID := "turn-reasoning"
	current.handleSessionEvent(sessionEvent(
		turnID,
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnStarted,
			OccurredAt: time.Now(),
		},
	))
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type: domain.EventModelDelta,
			Delta: &domain.LLMDelta{
				Reasoning: "Inspecting the layout\nUpdating the renderer",
			},
		},
	))

	transcript := plainTranscript(current)
	if strings.Contains(transcript, "Inspecting the layout") ||
		strings.Contains(transcript, "Updating the renderer") {
		t.Fatalf("transcript = %q, want raw reasoning outside transcript", transcript)
	}
	status := ansi.Strip(current.statusView())
	if strings.Contains(status, "Updating the renderer") ||
		strings.Contains(status, "Inspecting the layout") {
		t.Fatalf("status view = %q, want raw reasoning hidden", status)
	}
	// 有思考内容时乱码区展开到最大宽度。
	if !current.thinking {
		t.Fatal("thinking must be set once reasoning arrives")
	}
	if goal := current.thinkingGoal(); goal != scrambleTargetColumns(current.width) {
		t.Fatalf("thinking goal = %d, want expanded", goal)
	}
}

// TestReasoningSummaryTakesPriorityOverRawReasoning 验证同一一步骤收到摘要后，
// 状态行切换到摘要，并停止展示原始思考。
func TestReasoningSummaryTakesPriorityOverRawReasoning(t *testing.T) {
	current := testModel(t)
	turnID := "turn-reasoning-summary"
	current.handleSessionEvent(sessionEvent(
		turnID,
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnStarted,
			OccurredAt: time.Now(),
		},
	))
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type: domain.EventModelDelta,
			Delta: &domain.LLMDelta{
				Reasoning: "private raw reasoning",
			},
		},
	))
	status := ansi.Strip(current.statusView())
	if strings.Contains(status, "private raw reasoning") {
		t.Fatalf("status view = %q, want raw reasoning hidden", status)
	}

	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type: domain.EventModelDelta,
			Delta: &domain.LLMDelta{
				ReasoningSummary: "Concise summary",
			},
		},
	))

	transcript := plainTranscript(current)
	if strings.Contains(transcript, "private raw reasoning") ||
		strings.Contains(transcript, "Concise summary") {
		t.Fatalf("transcript = %q, want reasoning outside transcript", transcript)
	}
	status = ansi.Strip(current.statusView())
	if strings.Contains(status, "Concise summary") ||
		strings.Contains(status, "private raw reasoning") {
		t.Fatalf("status view = %q, want all reasoning hidden", status)
	}
}

// TestAssistantRendersStreamingMarkdownAndCalibratesFinalMessage 验证流式批次
// 直接渲染 Markdown，并在模型步骤完成后校准为最终消息。
func TestAssistantRendersStreamingMarkdownAndCalibratesFinalMessage(t *testing.T) {
	current := testModel(t)
	turnID := "turn-markdown"
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type: domain.EventModelDelta,
			Delta: &domain.LLMDelta{
				Text: "# Heading\n\nStreaming **body**",
			},
		},
	))
	streaming := plainTranscript(current)
	if !strings.Contains(streaming, "Heading") ||
		!strings.Contains(streaming, "Streaming body") {
		t.Fatalf("streaming transcript = %q, want rendered Markdown", streaming)
	}
	if strings.Contains(streaming, "**body**") || strings.Contains(streaming, "# Heading") {
		t.Fatalf("streaming transcript exposes raw Markdown: %q", streaming)
	}
	if !strings.Contains(streaming, "▍") {
		t.Fatal("streaming assistant block does not contain a visible cursor")
	}
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type: domain.EventModelCompleted,
			Message: &domain.Message{
				Role:    domain.RoleAssistant,
				StepSeq: 1,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: "# Heading\n\nFinal **body**"},
				},
			},
		},
	))

	rendered := plainTranscript(current)
	if !strings.Contains(rendered, "Heading") {
		t.Fatal("rendered transcript does not contain Markdown heading")
	}
	if !strings.Contains(rendered, "Final body") {
		t.Fatal("rendered transcript was not calibrated to complete message")
	}
	if strings.Contains(rendered, "Streaming body") {
		t.Fatal("rendered transcript still contains the partial message")
	}
	if strings.Contains(rendered, "**") {
		t.Fatal("rendered transcript exposes raw Markdown emphasis markers")
	}
	if strings.Contains(rendered, "▍") {
		t.Fatal("completed transcript still contains a streaming cursor")
	}

	assistantBlocks := 0
	for _, currentBlock := range current.blocks {
		if currentBlock.kind == blockAssistant {
			assistantBlocks++
		}
	}
	if assistantBlocks != 1 {
		t.Fatalf("assistant block count = %d, want 1", assistantBlocks)
	}
}

// TestStreamingCursorFollowsLastVisibleCharacter 验证流式 Markdown 光标紧贴正文，
// 而不是被行尾空白推到终端右侧。
func TestStreamingCursorFollowsLastVisibleCharacter(t *testing.T) {
	current := testModel(t)
	current.handleSessionEvent(sessionEvent(
		"turn-cursor",
		1,
		domain.TurnEvent{
			Type: domain.EventModelDelta,
			Delta: &domain.LLMDelta{
				Text: "- Changed the value from old to",
			},
		},
	))

	var cursorLine string
	for _, line := range strings.Split(plainTranscript(current), "\n") {
		if strings.Contains(line, "▍") {
			cursorLine = line
			break
		}
	}
	if cursorLine == "" {
		t.Fatal("streaming transcript does not contain a cursor")
	}
	beforeCursor := strings.TrimSuffix(cursorLine, "▍")
	if trimmed := strings.TrimRight(beforeCursor, " \t"); trimmed != beforeCursor {
		for _, line := range strings.Split(current.transcriptView(), "\n") {
			if strings.Contains(line, "▍") {
				t.Logf("raw cursor line = %q", line)
				break
			}
		}
		t.Fatalf(
			"cursor is separated from text by trailing spaces: %q",
			cursorLine,
		)
	}
}

// scrolledHistoryModel 创建已经向上滚动到 transcript 历史位置的模型。
func scrolledHistoryModel(t *testing.T) *model {
	t.Helper()
	current := testModel(t)
	current.addBlock(&block{
		key:  "long-history",
		kind: blockAssistant,
		text: strings.Repeat("history line\n", 80),
	})
	current.relayout()
	current.viewport.GotoBottom()
	if current.viewport.YOffset == 0 {
		t.Fatal("test transcript does not exceed the viewport")
	}
	current.viewport.ScrollUp(5)
	if current.viewport.AtBottom() {
		t.Fatal("test transcript did not scroll away from the bottom")
	}
	return current
}

// TestTypingRevealsComposerWhenScrolledUp 验证输入框随历史滚出视口后，
// 开始打字会回到 transcript 底部，让输入内容重新可见。
func TestTypingRevealsComposerWhenScrolledUp(t *testing.T) {
	current := scrolledHistoryModel(t)
	before := current.viewport.YOffset
	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("draft"),
	})
	next, ok := updated.(*model)
	if !ok {
		t.Fatalf("updated model type = %T, want *model", updated)
	}
	if !next.viewport.AtBottom() {
		t.Fatalf(
			"typing did not reveal the composer: before=%d after=%d",
			before,
			next.viewport.YOffset,
		)
	}
	if next.composer.Value() != "draft" {
		t.Fatalf("composer value = %q, want draft", next.composer.Value())
	}
}

// TestStatusAndComposerStayFixedWhileScrollingHistory 验证状态行和输入组件
// 固定在视口下方，向上翻历史时仍然停在底部。
//
// 它们不再属于滚动内容：心跳只重画这几行，transcript 不必跟着重建。
func TestStatusAndComposerStayFixedWhileScrollingHistory(t *testing.T) {
	current := testModel(t)
	current.addBlock(&block{
		key:  "scroll-layout-history",
		kind: blockAssistant,
		text: strings.Repeat("history line\n", 80),
	})
	current.running = true
	current.startedAt = time.Now()
	current.relayout()
	current.viewport.GotoBottom()

	mark := runningStatusMark(current, 3*time.Second)
	bottom := ansi.Strip(current.View())
	if !strings.Contains(bottom, mark) ||
		!strings.Contains(bottom, textComposerPlaceholder) {
		t.Fatalf("bottom view is missing status or composer:\n%s", bottom)
	}

	current.viewport.GotoTop()
	top := ansi.Strip(current.View())
	if !strings.Contains(top, mark) ||
		!strings.Contains(top, textComposerPlaceholder) {
		t.Fatalf("fixed chrome should stay visible after scrolling up:\n%s", top)
	}
	// 滚到顶部应该看到欢迎页，证明视口确实翻到头了。
	if !strings.Contains(top, welcomeWideLogo[0]) {
		t.Fatalf("top of history should show the welcome logo:\n%s", top)
	}
}

// TestWelcomeStaysAnchoredAfterFirstInput 验证添加第一条用户消息时，
// 欢迎 logo 不会被底部对齐逻辑推下来。
func TestWelcomeStaysAnchoredAfterFirstInput(t *testing.T) {
	current := testModel(t)
	before := screenLineContaining(t, current, welcomeWideLogo[0])

	current.addUserBlock("first request", "")
	current.relayout()
	after := screenLineContaining(t, current, welcomeWideLogo[0])
	if after != before {
		t.Fatalf("welcome line moved after first input: before=%d after=%d", before, after)
	}
}

// TestHistoryNavigationKeepsDraft 验证输入框已有草稿时上下键不回放历史输入，
// 草稿内容原样保留。
func TestHistoryNavigationKeepsDraft(t *testing.T) {
	current := scrolledHistoryModel(t)
	current.inputHistory = []string{"older request", "latest request"}
	current.composer.SetValue("current\ndraft")
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyUp})
	current = updated.(*model)
	if current.composer.Value() != "current\ndraft" {
		t.Fatalf("composer after up = %q, want draft kept", current.composer.Value())
	}
	if current.historyIndex >= 0 {
		t.Fatalf("history index = %d, want no history navigation", current.historyIndex)
	}
	if got := current.composer.Line(); got != 0 {
		t.Fatalf("composer line after up = %d, want cursor moved inside the draft", got)
	}

	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyDown})
	current = updated.(*model)
	if current.composer.Value() != "current\ndraft" {
		t.Fatalf("composer after down = %q, want draft kept", current.composer.Value())
	}
	if got := current.composer.Line(); got != 1 {
		t.Fatalf("composer line after down = %d, want cursor moved back", got)
	}
}

// TestHistoryNavigationScrollsTranscriptToBottom 验证输入框为空时上下键回放
// 历史输入，并立即回到底部。
func TestHistoryNavigationScrollsTranscriptToBottom(t *testing.T) {
	current := scrolledHistoryModel(t)
	current.inputHistory = []string{"older request", "latest request"}
	current.composer.Reset()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyUp})
	current = updated.(*model)
	if current.composer.Value() != "latest request" {
		t.Fatalf("composer after first up = %q, want latest history", current.composer.Value())
	}
	if !current.viewport.AtBottom() {
		t.Fatal("history recall did not return the transcript to the bottom")
	}

	current.viewport.ScrollUp(5)
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyUp})
	current = updated.(*model)
	if current.composer.Value() != "older request" {
		t.Fatalf("composer after second up = %q, want older history", current.composer.Value())
	}
	if !current.viewport.AtBottom() {
		t.Fatal("second history recall did not return the transcript to the bottom")
	}

	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyDown})
	current = updated.(*model)
	if current.composer.Value() != "latest request" {
		t.Fatalf("composer after first down = %q, want latest history", current.composer.Value())
	}
	updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyDown})
	current = updated.(*model)
	if current.composer.Value() != "" {
		t.Fatalf("composer after final down = %q, want empty composer", current.composer.Value())
	}
	if current.historyIndex >= 0 {
		t.Fatalf("history index = %d, want navigation reset", current.historyIndex)
	}
}

// TestHomeAndEndJumpToTranscriptBoundaries 验证 Home 和 End 可以直接跳到
// transcript 顶部和底部。
func TestHomeAndEndJumpToTranscriptBoundaries(t *testing.T) {
	homeKeys := []tea.KeyMsg{
		{Type: tea.KeyHome},
		{Type: tea.KeyCtrlHome},
		{Type: tea.KeyShiftHome},
		{Type: tea.KeyCtrlShiftHome},
		{Type: tea.KeyCtrlA},
	}
	for _, key := range homeKeys {
		current := scrolledHistoryModel(t)
		updated, _ := current.Update(key)
		current = updated.(*model)
		if current.viewport.YOffset != 0 {
			t.Fatalf(
				"home key %q offset = %d, want transcript top",
				key.String(),
				current.viewport.YOffset,
			)
		}
	}

	endKeys := []tea.KeyMsg{
		{Type: tea.KeyEnd},
		{Type: tea.KeyCtrlEnd},
		{Type: tea.KeyShiftEnd},
		{Type: tea.KeyCtrlShiftEnd},
		{Type: tea.KeyCtrlE},
	}
	for _, key := range endKeys {
		current := scrolledHistoryModel(t)
		updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyHome})
		current = updated.(*model)
		updated, _ = current.Update(key)
		current = updated.(*model)
		if !current.viewport.AtBottom() {
			t.Fatalf(
				"end key %q did not move the transcript to the bottom",
				key.String(),
			)
		}
	}
}

// TestSubmitScrollsTranscriptToBottom 验证发送消息后 transcript 一定回到底部。
func TestSubmitScrollsTranscriptToBottom(t *testing.T) {
	current := scrolledHistoryModel(t)
	current.composer.SetValue("send\nthis\nmultiline draft")
	current.composer.CursorEnd()
	current.relayout()
	current.viewport.ScrollUp(5)
	_ = current.submit()
	current.relayout()
	if !current.viewport.AtBottom() {
		t.Fatal("submit did not return the transcript to the bottom")
	}
	if len(current.inputHistory) != 1 ||
		current.inputHistory[0] != "send\nthis\nmultiline draft" {
		t.Fatalf("input history = %#v, want submitted draft", current.inputHistory)
	}
}

// TestStatusGroupHasGapAboveTranscript 验证运行状态位于输入框上方，
// 与上方对话和下方输入卡片之间各留一行间隔。
func TestStatusGroupHasGapAboveTranscript(t *testing.T) {
	current := testModel(t)
	// 历史要填满视口：状态行上方的两行才固定是「最后一行历史 + 空行」。
	for index := 0; index < 40; index++ {
		current.addBlock(&block{
			key:  fmt.Sprintf("layout-history-%d", index),
			kind: blockAssistant,
			text: fmt.Sprintf("layout line %d", index),
		})
	}
	current.running = true
	mark := runningStatusMark(current, 3*time.Second)

	lines := strings.Split(ansi.Strip(current.View()), "\n")
	statusIndex := -1
	for index, line := range lines {
		if strings.Contains(line, mark) {
			statusIndex = index
			break
		}
	}
	if statusIndex < 2 || statusIndex+1 >= len(lines) {
		t.Fatalf("status line index = %d, lines = %d", statusIndex, len(lines))
	}
	if strings.Contains(lines[statusIndex], "╭") {
		t.Fatalf(
			"status line = %q, want a separate row above the composer",
			lines[statusIndex],
		)
	}
	if strings.TrimSpace(lines[statusIndex-1]) != "" {
		t.Fatalf("status group has no blank gap above it: %q", lines[statusIndex-1])
	}
	if !strings.Contains(lines[statusIndex-2], "layout line") {
		t.Fatalf(
			"last transcript line before status group = %q, want history content",
			lines[statusIndex-2],
		)
	}
	if strings.TrimSpace(lines[statusIndex+1]) != "" {
		t.Fatalf(
			"line below the status = %q, want a blank gap before the dock",
			lines[statusIndex+1],
		)
	}
	indent, _, _ := composerLayout(current.width)
	if !strings.HasPrefix(lines[statusIndex+2], strings.Repeat(" ", indent)+"╭") {
		t.Fatalf(
			"line below the gap = %q, want composer top border",
			lines[statusIndex+2],
		)
	}
}

// TestCompletedTurnShowsElapsedAboveComposer 验证成功轮次结束后在对话与
// 输入卡片之间展示总耗时，并在下一次提交时清除。
func TestCompletedTurnShowsElapsedAboveComposer(t *testing.T) {
	current := testModel(t)
	startedAt := time.Now().Add(-4 * time.Second)
	turnID := "turn-completed-elapsed"
	current.handleSessionEvent(sessionEvent(
		turnID,
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnStarted,
			OccurredAt: startedAt,
		},
	))
	current.handleSessionEvent(sessionEvent(
		turnID,
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnCompleted,
			OccurredAt: startedAt.Add(3200 * time.Millisecond),
		},
	))
	current.relayout()

	if current.completedElapsed != 3200*time.Millisecond {
		t.Fatalf(
			"completed elapsed = %s, want 3.2s",
			current.completedElapsed,
		)
	}
	completedAt := startedAt.Add(3200 * time.Millisecond).Format("15:04")
	wantStatus := fmt.Sprintf(
		textTurnElapsedFormat,
		formatDurationCompact(current.completedElapsed),
		completedAt,
	)
	status := ansi.Strip(current.statusLineView())
	if !strings.Contains(status, wantStatus) {
		t.Fatalf("completed status = %q, want %q", status, wantStatus)
	}

	lines := strings.Split(ansi.Strip(current.View()), "\n")
	statusIndex := -1
	for index, line := range lines {
		if strings.Contains(line, completedAt) {
			statusIndex = index
			break
		}
	}
	if statusIndex < 2 || statusIndex+1 >= len(lines) {
		t.Fatalf("completed status line index = %d, lines = %d", statusIndex, len(lines))
	}
	if strings.Contains(lines[statusIndex], "╭") {
		t.Fatalf(
			"completed status = %q, want a separate row above the composer",
			lines[statusIndex],
		)
	}
	if strings.TrimSpace(lines[statusIndex-1]) != "" {
		t.Fatalf("completed status has no gap above it: %q", lines[statusIndex-1])
	}
	// 状态行与输入卡片之间留一行间隔。
	if strings.TrimSpace(lines[statusIndex+1]) != "" {
		t.Fatalf("completed status has no gap below it: %q", lines[statusIndex+1])
	}
	indent, _, _ := composerLayout(current.width)
	if !strings.HasPrefix(lines[statusIndex+2], strings.Repeat(" ", indent)+"╭") {
		t.Fatalf(
			"completed status is not above composer: %q",
			lines[statusIndex+2],
		)
	}
	if top := strings.Split(ansi.Strip(current.composerFrame()), "\n")[0]; strings.Contains(
		top,
		completedAt,
	) {
		t.Fatalf("top border = %q, want no elapsed text", top)
	}

	current.composer.SetValue("next request")
	_ = current.submit()
	if current.completedElapsed != 0 {
		t.Fatalf("completed elapsed was not cleared: %s", current.completedElapsed)
	}
}

// TestQueueDuringTurnStartKeepsDraft 验证轮次仍在启动时不会向空轮次投递排队输入。
func TestQueueDuringTurnStartKeepsDraft(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.starting = true
	current.composer.SetValue("queued while starting")

	command := current.queueMessage()
	if command != nil {
		t.Fatal("queueMessage() returned a command before the turn id is known")
	}
	if got := current.composer.Value(); got != "queued while starting" {
		t.Fatalf("composer value = %q, want draft preserved", got)
	}
	if current.queuedCount != 0 {
		t.Fatalf("queuedCount = %d, want 0", current.queuedCount)
	}
}

// TestAltEnterKeepsMultilineDraftVisible 验证 Alt+Enter 换行后两行草稿都保留。
func TestAltEnterKeepsMultilineDraftVisible(t *testing.T) {
	current := testModel(t)
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("line one")},
		{Type: tea.KeyEnter, Alt: true},
		{Type: tea.KeyRunes, Runes: []rune("line two")},
	} {
		updated, _ := current.Update(key)
		current = updated.(*model)
	}

	if got := current.composer.Value(); got != "line one\nline two" {
		t.Fatalf("composer value = %q, want two lines", got)
	}
	view := ansi.Strip(current.View())
	if !strings.Contains(view, "line one") || !strings.Contains(view, "line two") {
		t.Fatalf("multiline composer does not show both lines:\n%s", view)
	}
}

// TestToolFileChangeRendersCompactAndDetailedDiff 验证文件改动跟随工具完成事件展示。
func TestToolFileChangeRendersCompactAndDetailedDiff(t *testing.T) {
	current := testModel(t)
	turnID := "turn-diff"
	startedAt := time.Now()
	call := domain.ToolCallPart{
		CallID:    "call-diff",
		Name:      "edit",
		Arguments: []byte(`{"path":"main.go"}`),
	}
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type:       domain.EventToolStarted,
			OccurredAt: startedAt,
			ToolCall:   &call,
		},
	))
	result := domain.ToolResult{
		Content: "Successfully replaced 2 blocks in main.go.",
		FileChanges: []domain.FileChange{
			{
				Path: "main.go",
				Kind: domain.FileChangeUpdated,
				UnifiedDiff: strings.Join([]string{
					"--- a/main.go",
					"+++ b/main.go",
					"@@ -1,4 +1,4 @@",
					" package main",
					`-import "old"`,
					`+import "new"`,
					" ",
					" func main() {",
					"-    old()",
					"+    new()",
					" }",
				}, "\n"),
				AddedLines:   2,
				RemovedLines: 2,
			},
		},
	}
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type:       domain.EventToolCompleted,
			OccurredAt: startedAt.Add(450 * time.Millisecond),
			ToolCall:   &call,
			ToolResult: &result,
		},
	))

	compact := plainTranscript(current)
	if !strings.Contains(compact, "edit(path=main.go)") {
		t.Fatalf("transcript does not contain the tool signature: %q", compact)
	}
	if !strings.Contains(compact, "+2 −2") {
		t.Fatal("transcript does not contain file line statistics")
	}
	if !strings.Contains(compact, `import "new"`) {
		t.Fatal("transcript does not contain the beginning of the diff")
	}
	// 九个 diff 行没有超出折叠上限，整段直接展开，且不留折叠提示。
	if !strings.Contains(compact, "new()") {
		t.Fatalf("transcript does not contain the whole diff: %q", compact)
	}
	if strings.Contains(compact, "more lines") {
		t.Fatalf("transcript collapsed a diff within the limit: %q", compact)
	}
	if strings.Contains(compact, "@@") {
		t.Fatal("transcript contains a hunk header")
	}
	if strings.Contains(compact, "ctrl+t") {
		t.Fatal("compact transcript contains the removed ctrl+t shortcut")
	}
	if strings.Contains(compact, "Successfully replaced") {
		t.Fatal("compact transcript shows redundant write success text")
	}
}

// TestLongToolOutputIsCollapsed 验证普通工具输出在 compact 视图中限制行数。
func TestLongToolOutputIsCollapsed(t *testing.T) {
	current := testModel(t)
	turnID := "turn-output"
	call := domain.ToolCallPart{
		CallID:    "call-output",
		Name:      "read",
		Arguments: []byte(`{"path":"long.txt"}`),
	}
	lines := make([]string, 0, 20)
	for index := 1; index <= 20; index++ {
		lines = append(lines, fmt.Sprintf("line %d", index))
	}
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type:     domain.EventToolCompleted,
			ToolCall: &call,
			ToolResult: &domain.ToolResult{
				Content: strings.Join(lines, "\n"),
			},
		},
	))

	compact := plainTranscript(current)
	if !strings.Contains(compact, "read(path=long.txt)") {
		t.Fatalf("transcript does not contain the tool signature: %q", compact)
	}
	// 折叠上限是 8 行：保留首 4 行与尾 4 行，中间折叠。
	if !strings.Contains(compact, "line 4") {
		t.Fatal("transcript does not contain the head preview")
	}
	if !strings.Contains(compact, "line 20") {
		t.Fatal("transcript does not contain the tail preview")
	}
	if strings.Contains(compact, "line 9") {
		t.Fatal("transcript contains output beyond the preview limit")
	}
	if !strings.Contains(compact, "… 12 more lines") {
		t.Fatal("transcript does not report hidden output lines")
	}
	if strings.Contains(compact, "ctrl+o") {
		t.Fatal("transcript still advertises the removed ctrl+o shortcut")
	}
	if strings.Contains(compact, "ctrl+t") {
		t.Fatal("compact transcript contains the removed ctrl+t shortcut")
	}
}

// TestToolOutputTruncatesLongLines 验证长行被截断成单行，而不是硬换行撑高预览。
func TestToolOutputTruncatesLongLines(t *testing.T) {
	current := testModel(t)
	rendered := current.renderToolOutput(strings.Repeat("x", 200), 40, "", false)
	if len(rendered) != 1 {
		t.Fatalf("rendered lines = %d, want 1: %q", len(rendered), rendered)
	}
	line := ansi.Strip(rendered[0])
	if !strings.HasSuffix(line, "…") {
		t.Fatalf("rendered line = %q, want a truncated line", line)
	}
	if width := ansi.StringWidth(line); width > 40 {
		t.Fatalf("rendered line width = %d, want <= 40", width)
	}
}

// TestFailedToolOutputKeepsMoreLines 验证失败输出保留更多预览行。
func TestFailedToolOutputKeepsMoreLines(t *testing.T) {
	current := testModel(t)
	lines := make([]string, 0, 30)
	for index := 1; index <= 30; index++ {
		lines = append(lines, fmt.Sprintf("line %d", index))
	}
	content := strings.Join(lines, "\n")

	failed := ansi.Strip(strings.Join(current.renderToolOutput(content, 40, "", true), "\n"))
	if !strings.Contains(failed, "line 6") {
		t.Fatalf("failed preview = %q, want the sixth head line", failed)
	}
	if strings.Contains(failed, "line 7") {
		t.Fatalf("failed preview = %q, want no line beyond the head limit", failed)
	}
	if !strings.Contains(failed, "line 25") {
		t.Fatalf("failed preview = %q, want the sixth tail line", failed)
	}
	if !strings.Contains(failed, "… 18 more lines") {
		t.Fatalf("failed preview = %q, want the hidden line hint", failed)
	}

	succeeded := ansi.Strip(strings.Join(current.renderToolOutput(content, 40, "", false), "\n"))
	if strings.Contains(succeeded, "line 5") {
		t.Fatalf("successful preview = %q, want only four head lines", succeeded)
	}
	if !strings.Contains(succeeded, "… 22 more lines") {
		t.Fatalf("successful preview = %q, want the hidden line hint", succeeded)
	}
}

// TestToolOutputCollapsesBlankLines 验证连续空行折叠成一行，且末尾空行不占行。
func TestToolOutputCollapsesBlankLines(t *testing.T) {
	current := testModel(t)
	rendered := current.renderToolOutput("first\n\n\n\nsecond\n\n", 40, "", false)
	plain := ansi.Strip(strings.Join(rendered, "\n"))
	if plain != "first\n\nsecond" {
		t.Fatalf("rendered output = %q, want collapsed blank lines", plain)
	}
}

// TestTurnStartedActivatesQueuedUserBlocks 验证排队输入在后续轮次开始时转为普通状态。
func TestTurnStartedActivatesQueuedUserBlocks(t *testing.T) {
	current := testModel(t)
	current.addUserBlock("queued task", "queued")
	current.queuedCount = 1
	current.handleSessionEvent(sessionEvent(
		"turn-followup",
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnStarted,
			OccurredAt: time.Now(),
		},
	))

	if current.queuedCount != 0 {
		t.Fatalf("queuedCount = %d, want 0", current.queuedCount)
	}
	for _, currentBlock := range current.blocks {
		if currentBlock.kind == blockUser && currentBlock.meta != "" {
			t.Fatalf("user block meta = %q, want empty", currentBlock.meta)
		}
	}
}

// TestModelRetryEventUsesDynamicStatus 验证重试事件只更新运行状态栏，
// 并依次展示下一次尝试序号和退避时间。
func TestModelRetryEventUsesDynamicStatus(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.startedAt = time.Now()
	current.handleSessionEvent(sessionEvent(
		"turn-retry",
		1,
		domain.TurnEvent{
			Type: domain.EventModelRetry,
			Retry: &domain.ModelRetry{
				Attempt:     2,
				MaxAttempts: 3,
				Delay:       100 * time.Millisecond,
				Err:         errors.New("connection reset"),
			},
		},
	))

	status := ansi.Strip(current.statusView())
	if !strings.Contains(status, "retry 2/3") ||
		!strings.Contains(status, "in 100ms") {
		t.Fatalf("status = %q, want first retry progress", status)
	}
	if strings.Contains(status, "connection reset") {
		t.Fatalf("status = %q, want retry reason omitted", status)
	}
	if transcript := plainTranscript(current); strings.Contains(transcript, "retry") {
		t.Fatalf("transcript = %q, want retry state outside transcript", transcript)
	}

	current.handleSessionEvent(sessionEvent(
		"turn-retry",
		1,
		domain.TurnEvent{
			Type: domain.EventModelRetry,
			Retry: &domain.ModelRetry{
				Attempt:     3,
				MaxAttempts: 3,
				Delay:       200 * time.Millisecond,
				Err:         errors.New("connection reset"),
			},
		},
	))
	status = ansi.Strip(current.statusView())
	if !strings.Contains(status, "retry 3/3") ||
		!strings.Contains(status, "in 200ms") {
		t.Fatalf("status = %q, want second retry progress", status)
	}
	if strings.Contains(status, "retry 2/3") {
		t.Fatalf("status = %q, want previous retry replaced", status)
	}

	current.handleSessionEvent(sessionEvent(
		"turn-retry",
		1,
		domain.TurnEvent{
			Type:  domain.EventModelDelta,
			Delta: &domain.LLMDelta{ReasoningSummary: "checking the result"},
		},
	))
	status = ansi.Strip(current.statusView())
	if strings.Contains(status, "重试") {
		t.Fatalf("status = %q, want retry state cleared after output", status)
	}
	if strings.Contains(status, "checking the result") {
		t.Fatalf("status = %q, want reasoning hidden behind the animation", status)
	}
}

// TestViewAndHelpStayWithinTerminalHeight 验证帮助面板计入固定布局高度。
func TestViewAndHelpStayWithinTerminalHeight(t *testing.T) {
	current := testModel(t)
	current.addNotice("Context compacted", "notice:compact")
	current.helpVisible = true
	current.relayout()

	view := current.View()
	if strings.TrimSpace(ansi.Strip(view)) == "" {
		t.Fatal("View() returned an empty interface")
	}
	if height := strings.Count(view, "\n") + 1; height > current.height {
		t.Fatalf("View() height = %d, terminal height = %d", height, current.height)
	}
	if current.viewport.Height < 1 {
		t.Fatalf("viewport height = %d, want positive", current.viewport.Height)
	}
	help := ansi.Strip(current.helpView())
	if !strings.Contains(help, "Keyboard") {
		t.Fatalf("help panel = %q, want English interface copy", help)
	}
}

// TestViewportHeightStaysFixedWhenTranscriptGrows 验证新会话的历史增长只增加
// 视口内部可滚动内容，不会改变内容窗口高度。
func TestViewportHeightStaysFixedWhenTranscriptGrows(t *testing.T) {
	current := testModel(t)
	current.height = 24
	current.relayout()
	height := current.viewport.Height

	for index := 0; index < 40; index++ {
		current.addNotice(
			fmt.Sprintf("history line %d", index),
			fmt.Sprintf("history:%d", index),
		)
	}
	current.relayout()

	if current.viewport.Height != height {
		t.Fatalf(
			"viewport height = %d, want fixed height %d",
			current.viewport.Height,
			height,
		)
	}
	if current.viewport.TotalLineCount() <= current.viewport.Height {
		t.Fatalf(
			"content lines = %d, want scrollable history beyond %d",
			current.viewport.TotalLineCount(),
			current.viewport.Height,
		)
	}
	if rendered := strings.Count(current.View(), "\n") + 1; rendered > current.height {
		t.Fatalf("View() height = %d, terminal height = %d", rendered, current.height)
	}
}

// TestHelpShowsDebugIdentifiersAfterTurnEnds 验证帮助面板在轮次结束后仍保留调试标识。
func TestHelpShowsDebugIdentifiersAfterTurnEnds(t *testing.T) {
	current := testModel(t)
	turnID := "turn_debug"
	current.handleSessionEvent(sessionEvent(
		turnID,
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnStarted,
			OccurredAt: time.Now(),
		},
	))
	current.handleSessionEvent(sessionEvent(
		turnID,
		0,
		domain.TurnEvent{Type: domain.EventTurnCompleted},
	))
	current.helpVisible = true
	current.relayout()

	help := ansi.Strip(current.helpView())
	if !strings.Contains(help, current.sessionID) {
		t.Fatalf("help panel = %q, want session id", help)
	}
	if !strings.Contains(help, turnID) {
		t.Fatalf("help panel = %q, want last turn id", help)
	}
	if strings.Contains(help, "ctrl+t") {
		t.Fatalf("help panel = %q, want removed ctrl+t shortcut omitted", help)
	}
}

// forceTrueColor 让当前测试使用稳定的 24 位终端颜色。
func forceTrueColor(t *testing.T) {
	t.Helper()
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() {
		lipgloss.SetColorProfile(profile)
	})
}

// TestRunningStatusUsesFaintTone 验证输入框上方的运行状态使用灰色调，
// 不再使用高亮的正文色。
func TestRunningStatusUsesFaintTone(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.running = true
	current.startedAt = time.Now()
	mark := runningStatusMark(current, 3*time.Second)
	status := current.statusView()
	statusStyle := lastSGRBefore(status, mark)
	expected := lastSGRBefore(
		current.theme.faint.Render(mark),
		mark,
	)
	if statusStyle != expected {
		t.Fatalf("running status style = %q, want faint style %q", statusStyle, expected)
	}
	if strings.Contains(statusStyle, "48;") {
		t.Fatalf("running status uses a background panel: %q", statusStyle)
	}
}

// TestMouseWheelScrollsTranscriptAndKeepsHistory 验证鼠标滚轮可以查看历史，
// 且停留在历史位置时不会被后续输出抢回底部。
func TestMouseWheelScrollsTranscriptAndKeepsHistory(t *testing.T) {
	current := testModel(t)
	current.addBlock(&block{
		key:  "long-transcript",
		kind: blockAssistant,
		text: strings.Repeat("line\n", 80),
	})
	current.relayout()
	current.viewport.GotoBottom()
	before := current.viewport.YOffset
	if before == 0 {
		t.Fatal("test transcript does not exceed the viewport")
	}

	updated, _ := current.Update(tea.MouseMsg{
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonWheelUp,
	})
	current = updated.(*model)
	scrolled := current.viewport.YOffset
	if scrolled >= before {
		t.Fatalf("wheel up did not move viewport: before=%d after=%d", before, scrolled)
	}
	if current.viewport.AtBottom() {
		t.Fatal("viewport returned to the bottom after wheel up")
	}

	current.addBlock(&block{
		key:  "new-output",
		kind: blockNotice,
		text: "new output",
	})
	current.relayout()
	if current.viewport.YOffset != scrolled {
		t.Fatalf(
			"new output moved history position: before=%d after=%d",
			scrolled,
			current.viewport.YOffset,
		)
	}
}

// TestSessionClosedClearsRunningState 验证会话订阅断开后不再显示运行状态，
// 并停止仍处于流式状态的正文光标。
func TestSessionClosedClearsRunningState(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.activeTurnID = "turn-lagged"
	current.lastTurnID = current.activeTurnID
	current.startedAt = time.Now().Add(-7 * time.Minute)
	current.addBlock(&block{
		key:       "assistant:turn-lagged:1",
		kind:      blockAssistant,
		text:      "partial response",
		streaming: true,
		revision:  1,
	})
	current.relayout()

	updated, _ := current.Update(sessionClosedMessage{
		generation: current.eventGeneration,
	})
	next, ok := updated.(*model)
	if !ok {
		t.Fatalf("updated model type = %T, want *model", updated)
	}
	if next.running || next.starting {
		t.Fatalf(
			"closed session state running=%t starting=%t, want both false",
			next.running,
			next.starting,
		)
	}
	if next.activeTurnID != "" {
		t.Fatalf("active turn = %q after session close, want empty", next.activeTurnID)
	}
	if status := ansi.Strip(next.statusView()); status != "" {
		t.Fatalf("status view = %q after session close, want no running state", status)
	}
	for _, currentBlock := range next.blocks {
		if currentBlock.streaming {
			t.Fatalf("block %q is still streaming after session close", currentBlock.key)
		}
	}
}

// TestSessionEventsAreConsumedInBatch 验证界面一次可以按顺序处理多条已排队
// 事件，避免长回复期间逐 token 重渲染导致订阅落后。
func TestSessionEventsAreConsumedInBatch(t *testing.T) {
	current := testModel(t)
	events := make(chan runtime.SessionEvent, 3)
	events <- sessionEvent("turn-batch", 1, domain.TurnEvent{
		Type:  domain.EventModelDelta,
		Delta: &domain.LLMDelta{Text: "first "},
	})
	events <- sessionEvent("turn-batch", 1, domain.TurnEvent{
		Type:  domain.EventModelDelta,
		Delta: &domain.LLMDelta{Text: "second"},
	})
	events <- sessionEvent("turn-batch", 1, domain.TurnEvent{
		Type:   domain.EventTurnCompleted,
		Result: &domain.TurnResult{},
	})
	close(events)

	message := waitForSessionEvents(events, current.eventGeneration)()
	batch, ok := message.(sessionEventMessage)
	if !ok {
		t.Fatalf("message type = %T, want sessionEventMessage", message)
	}
	if len(batch.events) != 3 {
		t.Fatalf("batch size = %d, want 3", len(batch.events))
	}

	updated, _ := current.Update(batch)
	next, ok := updated.(*model)
	if !ok {
		t.Fatalf("updated model type = %T, want *model", updated)
	}
	transcript := plainTranscript(next)
	if !strings.Contains(transcript, "first second") {
		t.Fatalf("transcript = %q, want both streamed deltas", transcript)
	}
}

// TestErrorBlockShowsDebugIdentifiers 验证错误块附带会话和轮次标识。
func TestErrorBlockShowsDebugIdentifiers(t *testing.T) {
	current := testModel(t)
	turnID := "turn_error"
	current.handleSessionEvent(sessionEvent(
		turnID,
		1,
		domain.TurnEvent{
			Type: domain.EventStepFailed,
			Err:  errors.New("model request failed"),
		},
	))
	current.relayout()

	transcript := plainTranscript(current)
	if !strings.Contains(transcript, current.sessionID) {
		t.Fatalf("transcript = %q, want session id", transcript)
	}
	if !strings.Contains(transcript, turnID) {
		t.Fatalf("transcript = %q, want failed turn id", transcript)
	}
}

// TestFooterShowsModelDirectoryContextAndBranch 验证输入框下方保留模型名和
// 工作目录行，并在下一行左侧显示上下文占用、右侧显示当前分支。
func TestFooterShowsModelDirectoryContextAndBranch(t *testing.T) {
	current := testModel(t)
	current.width = 80
	current.gitBranch = "feature/composer-layout"
	current.relayout()

	footer := ansi.Strip(current.footerView())
	lines := strings.Split(footer, "\n")
	if len(lines) != 2 {
		t.Fatalf("footer = %q, want model and context rows", footer)
	}
	if !strings.HasPrefix(lines[0], current.modelName) {
		t.Fatalf("footer model line = %q, want model name", lines[0])
	}
	if !strings.HasSuffix(lines[0], current.workingDirectory) {
		t.Fatalf("footer model line = %q, want right-aligned directory", lines[0])
	}
	if !strings.HasPrefix(lines[1], "CTX ") {
		t.Fatalf("footer context line = %q, want context usage first", lines[1])
	}
	if !strings.HasSuffix(lines[1], current.gitBranch) {
		t.Fatalf("footer context line = %q, want right-aligned branch", lines[1])
	}
	for _, line := range lines {
		if width := ansi.StringWidth(line); width > current.width {
			t.Fatalf("footer width = %d, terminal width = %d", width, current.width)
		}
	}
}

// TestFooterShowsContextUsageAfterModelResponse 验证底部左侧展示最近一次模型
// 调用报告的真实上下文占用。
func TestFooterShowsContextUsageAfterModelResponse(t *testing.T) {
	current := testModel(t)
	current.width = 96
	current.gitBranch = "main"
	current.relayout()

	if footer := ansi.Strip(current.footerView()); !strings.Contains(footer, "CTX ") {
		t.Fatalf("footer = %q, want pending context usage", footer)
	}

	current.handleSessionEvent(sessionEvent(
		"turn-context",
		1,
		domain.TurnEvent{
			Type: domain.EventModelCompleted,
			Usage: &domain.LLMUsage{
				InputTokens:  12_000,
				OutputTokens: 800,
				TotalTokens:  12_800,
			},
			Message: &domain.Message{
				Role: domain.RoleAssistant,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: "done"},
				},
			},
		},
	))

	footer := ansi.Strip(current.footerView())
	lines := strings.Split(footer, "\n")
	if len(lines) != 2 {
		t.Fatalf("footer = %q, want model and context rows", footer)
	}
	bar := wantProgressBar(contextBarCellsFor(current.width), 10)
	if !strings.HasPrefix(lines[1], "CTX "+bar+" 10%") {
		t.Fatalf("footer context line = %q, want usage and percent", lines[1])
	}
	if !strings.HasSuffix(lines[1], "main") {
		t.Fatalf("footer context line = %q, want current branch", lines[1])
	}
	for _, line := range lines {
		if width := ansi.StringWidth(line); width > current.width {
			t.Fatalf("footer width = %d, terminal width = %d", width, current.width)
		}
	}
}

// TestFooterContextUsageDegradesOnNarrowTerminal 验证窄终端优先丢弃进度条，
// 保留上下文百分比，分支仍右对齐。
func TestFooterContextUsageDegradesOnNarrowTerminal(t *testing.T) {
	current := testModel(t)
	current.contextUsedTokens = 12_800
	current.gitBranch = "main"

	current.width = 30
	bar := wantProgressBar(contextBarCellsFor(current.width), 10)
	line := ansi.Strip(current.footerContextLine(30))
	if !strings.HasPrefix(line, "CTX "+bar+" 10%") {
		t.Fatalf("footer = %q, want progress bar and percent", line)
	}
	if !strings.HasSuffix(line, "main") {
		t.Fatalf("footer = %q, want branch suffix", line)
	}

	current.width = 20
	compact := ansi.Strip(current.footerContextLine(20))
	if !strings.HasPrefix(compact, "CTX 10%") {
		t.Fatalf("compact footer = %q, want percent only", compact)
	}
	if width := ansi.StringWidth(compact); width > 20 {
		t.Fatalf("compact footer width = %d, want at most 20", width)
	}
}

// TestStatusLineShowsRunningStateWithoutContext 验证运行状态在输入框上方
// 单独一行展示，不占用底部上下文行。
func TestStatusLineShowsRunningStateWithoutContext(t *testing.T) {
	current := testModel(t)
	current.width = 96
	current.running = true
	current.startedAt = time.Now()
	current.relayout()

	mark := runningStatusMark(current, 3*time.Second)
	status := ansi.Strip(current.statusLineView())
	if !strings.Contains(status, mark) {
		t.Fatalf("status line = %q, want running state with elapsed %q", status, mark)
	}
	if strings.Contains(status, "CTX ") {
		t.Fatalf("status line = %q, want context usage kept in the footer", status)
	}
	if footer := ansi.Strip(current.footerView()); !strings.Contains(footer, "CTX ") {
		t.Fatalf("footer = %q, want context usage while running", footer)
	}
}

// TestComposerGroupsInputAndFooter 验证输入框与模型信息紧邻对齐，
// 但模型信息仍位于输入框外。
func TestComposerGroupsInputAndFooter(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.composer.SetValue("draft value")
	current.relayout()

	dock := current.composerDock()
	frame := current.composerFrame()
	indent, cardWidth, _ := composerLayout(current.width)
	frameWidth := indent + cardWidth
	if width := lipgloss.Width(dock); width != frameWidth {
		t.Fatalf("composer dock width = %d, want %d", width, frameWidth)
	}
	if !strings.Contains(frame, "╭") || !strings.Contains(frame, "╰") {
		t.Fatalf("composer frame = %q, want rounded card border", frame)
	}
	if strings.Contains(frame, "\x1b[48;") {
		t.Fatalf("composer frame = %q, want no panel background", frame)
	}
	if strings.Contains(ansi.Strip(frame), "❯ ") ||
		strings.Contains(ansi.Strip(frame), "› ") {
		t.Fatalf("composer frame = %q, want no input prompt", frame)
	}

	for _, line := range strings.Split(frame, "\n")[1:] {
		if lineWidth := ansi.StringWidth(line); lineWidth != frameWidth {
			t.Fatalf(
				"composer line width = %d, want %d: %q",
				lineWidth,
				frameWidth,
				line,
			)
		}
	}

	lines := strings.Split(dock, "\n")
	body := ansi.Strip(lines[1])
	footer := ansi.Strip(lines[3])
	contextLine := ansi.Strip(lines[4])
	topLine := ansi.Strip(lines[0])
	bodyPrefix := strings.Repeat(" ", indent) + "│ "
	if !strings.HasPrefix(body, bodyPrefix) {
		t.Fatalf("composer body = %q, want tight padding prefix %q", body, bodyPrefix)
	}
	footerPrefix := strings.Repeat(" ", indent+2)
	if !strings.HasPrefix(footer, footerPrefix) {
		t.Fatalf("composer footer = %q, want aligned caption prefix %q", footer, footerPrefix)
	}
	if !strings.HasPrefix(topLine, strings.Repeat(" ", indent)+"╭─") {
		t.Fatalf(
			"composer top border = %q, want a plain top border without elapsed",
			topLine,
		)
	}
	if strings.HasPrefix(footer, bodyPrefix) {
		t.Fatalf("composer footer = %q, want caption outside the input border", footer)
	}
	if !strings.Contains(footer, current.modelName) {
		t.Fatalf("composer footer = %q, want model info", footer)
	}
	if !strings.HasSuffix(footer, current.workingDirectory) {
		t.Fatalf("composer footer = %q, want directory on the same row", footer)
	}
	if strings.Contains(footer, current.sessionID) {
		t.Fatalf("composer footer = %q, want session id hidden", footer)
	}
	if !strings.HasPrefix(contextLine, footerPrefix+"CTX ") {
		t.Fatalf(
			"composer context line = %q, want context usage after the caption prefix",
			contextLine,
		)
	}
	if current.gitBranch != "" && !strings.HasSuffix(contextLine, current.gitBranch) {
		t.Fatalf("composer context line = %q, want branch suffix", contextLine)
	}
	branchSuffix := current.theme.directory.Render(current.gitBranch)
	if current.gitBranch != "" && !strings.HasSuffix(lines[4], branchSuffix) {
		t.Fatalf(
			"composer context line = %q, want branch style suffix %q",
			lines[4],
			branchSuffix,
		)
	}
	if len(lines) != 5 {
		t.Fatalf(
			"composer dock height = %d lines, want card plus two footer rows",
			len(lines),
		)
	}
	if indent != 1 {
		t.Fatalf("composer indent = %d, want 1", indent)
	}
}

// TestComposerShowsLatestLinesAtHeightLimit 验证输入超过十行时高度停在上限，
// 窗口移到结尾显示最新内容，且不插入省略提示行。
func TestComposerShowsLatestLinesAtHeightLimit(t *testing.T) {
	current := testModel(t)
	values := make([]string, 0, maxComposerLines+2)
	for index := 1; index <= maxComposerLines+2; index++ {
		values = append(values, fmt.Sprintf("line-%02d", index))
	}
	current.composer.SetValue(strings.Join(values, "\n"))
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("!"),
	})
	current = updated.(*model)
	rendered := ansi.Strip(current.composerFrame())

	if got := composerBodyRows(current); got != maxComposerLines {
		t.Fatalf("composer height = %d, want %d", got, maxComposerLines)
	}
	if strings.Contains(rendered, "...") {
		t.Fatalf("composer frame = %q, want no overflow marker", rendered)
	}
	if !strings.Contains(rendered, "line-12!") {
		t.Fatalf("composer frame = %q, want latest input line", rendered)
	}
	if strings.Contains(rendered, "line-01") {
		t.Fatalf("composer frame = %q, want oldest lines scrolled out", rendered)
	}
}

// TestComposerCursorBlinksAtEndOfText 验证光标位于文末时仍使用反色空格闪烁。
func TestComposerCursorBlinksAtEndOfText(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.composer.SetValue("hello")
	current.composer.CursorEnd()
	current.relayout()

	current.composer.Cursor.Blink = false
	visible := current.composerFrame()
	if !strings.Contains(visible, "\x1b[7") {
		t.Fatalf("composer frame = %q, want reverse cursor at text end", visible)
	}
	if plain := ansi.Strip(visible); !strings.Contains(plain, "hello ") {
		t.Fatalf("composer frame = %q, want cursor after text", plain)
	}

	current.composer.Cursor.Blink = true
	hidden := current.composerFrame()
	if strings.Contains(hidden, "\x1b[7") {
		t.Fatalf("composer frame = %q, want cursor hidden during blink", hidden)
	}
}

// TestComposerOverflowCursorBlinksAtEndOfText 验证输入超过十行后，
// 可见末行仍保留闪烁光标。
func TestComposerOverflowCursorBlinksAtEndOfText(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	values := make([]string, 0, maxComposerLines+2)
	for index := 1; index <= maxComposerLines+2; index++ {
		values = append(values, fmt.Sprintf("line-%02d", index))
	}
	current.composer.SetValue(strings.Join(values, "\n"))
	current.composer.CursorEnd()
	current.relayout()

	current.composer.Cursor.Blink = false
	visible := current.composerFrame()
	if !strings.Contains(visible, "\x1b[7") {
		t.Fatalf("composer frame = %q, want overflow cursor", visible)
	}

	current.composer.Cursor.Blink = true
	hidden := current.composerFrame()
	if strings.Contains(hidden, "\x1b[7") {
		t.Fatalf("composer frame = %q, want overflow cursor hidden", hidden)
	}
}

// TestComposerShowsTenLinesWithoutOverflowMarker 验证刚好十行时完整显示，
// 不会被窗口截掉。
func TestComposerShowsTenLinesWithoutOverflowMarker(t *testing.T) {
	current := testModel(t)
	values := make([]string, 0, maxComposerLines)
	for index := 1; index <= maxComposerLines; index++ {
		values = append(values, fmt.Sprintf("line-%02d", index))
	}
	current.composer.SetValue(strings.Join(values, "\n"))
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("!"),
	})
	current = updated.(*model)
	rendered := ansi.Strip(current.composerFrame())

	if strings.Contains(rendered, "...") {
		t.Fatalf("composer frame = %q, want no overflow marker at ten lines", rendered)
	}
	if !strings.Contains(rendered, "line-01") ||
		!strings.Contains(rendered, "line-10!") {
		t.Fatalf("composer frame = %q, want all ten input lines", rendered)
	}
}

// TestComposerHeightCountsSoftWrappedLines 验证长行按显示宽度换行后也会增加
// 输入框高度，而不是只统计显式换行。
func TestComposerHeightCountsSoftWrappedLines(t *testing.T) {
	current := testModel(t)
	width := current.composer.Width()
	current.composer.SetValue(strings.Repeat("a", width*2+1))
	current.relayout()

	if got := composerBodyRows(current); got != 3 {
		t.Fatalf("composer height = %d, want 3 wrapped lines", got)
	}
}

// TestComposerGrowsWithContentOnly 验证空输入框只占一行，高度随内容增长，
// 到 maxComposerLines 就停住。
func TestComposerGrowsWithContentOnly(t *testing.T) {
	current := testModel(t)
	if got := composerBodyRows(current); got != 1 {
		t.Fatalf("empty composer rows = %d, want 1", got)
	}

	values := make([]string, 0, maxComposerLines+4)
	for index := 1; index <= maxComposerLines+4; index++ {
		values = append(values, fmt.Sprintf("line-%02d", index))
		if index == 3 {
			current.composer.SetValue(strings.Join(values, "\n"))
			if got := composerBodyRows(current); got != 3 {
				t.Fatalf("three lines rows = %d, want 3", got)
			}
		}
	}
	current.composer.SetValue(strings.Join(values, "\n"))
	if got := composerBodyRows(current); got != maxComposerLines {
		t.Fatalf("overflow rows = %d, want %d", got, maxComposerLines)
	}
}

// TestComposerWrapMatchesTextarea 验证输入框的行数统计与 textarea 自己渲染的
// 行数一致。两侧一旦使用不同换行算法，光标就会落到错误的显示行上。
func TestComposerWrapMatchesTextarea(t *testing.T) {
	current := testModel(t)
	width := current.composer.Width()
	cases := []string{
		"",
		"hello",
		strings.Repeat("a", width),
		strings.Repeat("a", width+1),
		strings.Repeat("中文内容", width/4),
		"word " + strings.Repeat("超宽单词", width) + " tail",
		"a  b\tc\n\nd\n",
		strings.Repeat("wrapped line words ", 20),
		"emoji 👨\u200d👩\u200d👧 family",
		"heart ❤️ and 👨\u200d👩\u200d👧\u200d👦",
		"combining e\u0301 a\u0308",
		"flag 🇨🇳🇯🇵 tail",
	}
	for _, value := range cases {
		if got, want := composerWrapRows(value, width), textareaRowCount(t, current, value); got != want {
			t.Fatalf("display rows for %q = %d, want %d (textarea)", value, got, want)
		}
	}
}

// TestComposerWrapMatchesTextareaAtNarrowWidths 验证窄宽度下逐字符断行的结果
// 仍与 textarea 一致。
//
// 超宽单词、grapheme cluster 在窄宽度下会被切到 cluster 内部，测量方式一旦
// 从「逐 rune 前缀」改成「整 cluster」，显示的换行位置就会和光标对不上。
func TestComposerWrapMatchesTextareaAtNarrowWidths(t *testing.T) {
	current := testModel(t)
	cases := []string{
		strings.Repeat("👨\u200d👩\u200d👧", 6),
		strings.Repeat("❤️ 👍🏽 ", 4),
		"mixed 中文 and 👍🏽 ascii words here",
		"combining e\u0301 a\u0308 o\u0308",
	}
	for _, width := range []int{2, 3, 4, 5, 12} {
		for _, value := range cases {
			got := composerWrapRows(value, width)
			want := textareaRowCountAtWidth(t, current, value, width)
			if got != want {
				t.Errorf("width=%d rows for %q = %d, want %d (textarea)", width, value, got, want)
			}
		}
	}
}

// composerWrapRows 统计一段文本按显示宽度换行后的行数。
func composerWrapRows(value string, width int) int {
	total := 0
	for _, wrapped := range composerVisualLines(value, width) {
		total += len(wrapped)
	}
	return max(1, total)
}

// composerBodyRows 返回输入卡片正文实际渲染出的行数。
//
// 卡片高度只有这一个来源：先渲染正文，再按它的行数画框。
func composerBodyRows(current *model) int {
	_, _, contentWidth := composerLayout(max(1, current.width))
	return len(current.composerContentLines(contentWidth))
}

// textareaRowCount 用 textarea 自己的渲染结果统计内容行数。
//
// 空行补齐写在每行行首的哨兵字符上，遇到第一个哨兵即说明内容已经结束。
func textareaRowCount(t *testing.T, current *model, value string) int {
	t.Helper()
	return textareaRowCountAtWidth(t, current, value, current.composer.Width())
}

// textareaRowCountAtWidth 用指定宽度统计 textarea 自己渲染出的内容行数。
func textareaRowCountAtWidth(t *testing.T, current *model, value string, width int) int {
	t.Helper()
	probe := current.composer
	probe.EndOfBufferCharacter = 0
	probe.SetWidth(width)
	probe.SetValue(value)
	probe.SetHeight(maxTranscriptBlocks)
	rows := 0
	for _, line := range strings.Split(probe.View(), "\n") {
		if strings.ContainsRune(line, 0) {
			break
		}
		rows++
	}
	return rows
}

// TestComposerKeepsCursorVisibleAfterWrappedPaste 验证粘贴多行文本、末行发生
// 软换行时输入框仍然显示光标，而不是少算一行把光标挤出可见区域。
func TestComposerKeepsCursorVisibleAfterWrappedPaste(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	text := strings.Join([]string{
		"gamma",
		"delta",
		"alpha",
		"delta 中文内容 中文内容 alpha 中文内容 gamma alpha 中文内容 gamma gamma delta",
		"epsilon",
		strings.Repeat("delta gamma delta delta ", 6) + "tail",
	}, "\n")

	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune(text),
		Paste: true,
	})
	current = updated.(*model)
	current.composer.Cursor.Blink = false

	frame := current.composerFrame()
	if !strings.Contains(frame, "\x1b[7") {
		t.Fatalf(
			"composer frame = %q, want visible cursor after wrapped paste",
			ansi.Strip(frame),
		)
	}
	plain := ansi.Strip(frame)
	if !strings.Contains(plain, "tail") {
		t.Fatalf("composer frame = %q, want last wrapped row shown", plain)
	}
	if got, want := lipgloss.Height(frame), composerBodyRows(current)+2; got != want {
		t.Fatalf("composer frame height = %d, want %d", got, want)
	}
}

// TestComposerOverflowCursorStaysVisibleWhileDeleting 验证输入超过十行后，
// 继续删除字符时窗口仍展示结尾内容并保留光标。
func TestComposerOverflowCursorStaysVisibleWhileDeleting(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	lines := make([]string, 0, 24)
	for index := 1; index <= 24; index++ {
		lines = append(lines, fmt.Sprintf("line-%02d %s", index, strings.Repeat("补", 30)))
	}
	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune(strings.Join(lines, "\n")),
		Paste: true,
	})
	current = updated.(*model)

	for step := 0; step < 6; step++ {
		current.composer.Cursor.Blink = false
		frame := current.composerFrame()
		plain := ansi.Strip(frame)
		if !strings.Contains(frame, "\x1b[7") {
			t.Fatalf("step %d: composer frame = %q, want visible cursor", step, plain)
		}
		if strings.Contains(plain, "...") {
			t.Fatalf("step %d: composer frame = %q, want no overflow marker", step, plain)
		}
		if got, want := lipgloss.Height(frame), maxComposerLines+2; got != want {
			t.Fatalf("step %d: composer frame height = %d, want %d", step, got, want)
		}
		updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyBackspace})
		current = updated.(*model)
	}
}

// TestComposerOverflowFollowsCursorUpwards 验证超长草稿里把光标移到上方时，
// 窗口跟随光标移动，不会让光标停在不显示的行上。
func TestComposerOverflowFollowsCursorUpwards(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	lines := make([]string, 0, 20)
	for index := 1; index <= 20; index++ {
		lines = append(lines, fmt.Sprintf("row-%02d", index))
	}
	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune(strings.Join(lines, "\n")),
		Paste: true,
	})
	current = updated.(*model)
	for step := 0; step < 15; step++ {
		updated, _ = current.Update(tea.KeyMsg{Type: tea.KeyUp})
		current = updated.(*model)
	}
	current.composer.Cursor.Blink = false

	frame := current.composerFrame()
	if !strings.Contains(frame, "\x1b[7") {
		t.Fatalf("composer frame = %q, want visible cursor above the tail", ansi.Strip(frame))
	}
	plain := ansi.Strip(frame)
	if !strings.Contains(plain, "row-05") {
		t.Fatalf("composer frame = %q, want window following the cursor", plain)
	}
	if strings.Contains(plain, "row-01") {
		t.Fatalf("composer frame = %q, want rows above the window hidden", plain)
	}
}

// TestComposerPasteNormalizesCRLF 验证粘贴 Windows 换行文本不会多出空行。
func TestComposerPasteNormalizesCRLF(t *testing.T) {
	current := testModel(t)
	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("first\r\nsecond\r\n"),
		Paste: true,
	})
	current = updated.(*model)

	if got, want := current.composer.Value(), "first\nsecond\n"; got != want {
		t.Fatalf("composer value = %q, want %q", got, want)
	}
}

// TestFooterKeepsBranchOnNarrowTerminal 验证底部栏空间不足时仍保留当前分支，
// 并截断分支文本，不再展示 session 标识。
func TestFooterKeepsBranchOnNarrowTerminal(t *testing.T) {
	current := testModel(t)
	current.width = 30
	current.height = 24
	current.modelName = "very-long-model-name"
	current.sessionID = "session_1234567890abcdef12345678"
	current.gitBranch = "feature/a-very-long-branch-name"
	current.relayout()

	footer := ansi.Strip(current.footerView())
	lines := strings.Split(footer, "\n")
	if len(lines) != 2 {
		t.Fatalf("footer = %q, want model and context rows", footer)
	}
	if !strings.HasPrefix(lines[0], current.modelName) {
		t.Fatalf("footer model line = %q, want model name", lines[0])
	}
	if !strings.Contains(lines[0], "…") {
		t.Fatalf("footer model line = %q, want truncated directory", lines[0])
	}
	if strings.Contains(footer, current.sessionID) {
		t.Fatalf("footer = %q, want session id hidden", footer)
	}
	if !strings.HasSuffix(lines[1], "…") {
		t.Fatalf("footer context line = %q, want truncated branch", lines[1])
	}
	for _, line := range lines {
		if width := ansi.StringWidth(line); width > current.width {
			t.Fatalf("footer width = %d, terminal width = %d", width, current.width)
		}
	}
}

// TestCtrlTIsDisabled 验证移除视图切换后 ctrl+t 不会修改输入框内容。
func TestCtrlTIsDisabled(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("ab")
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	next, ok := updated.(*model)
	if !ok {
		t.Fatalf("updated model type = %T, want *model", updated)
	}
	if next.composer.Value() != "ab" {
		t.Fatalf("composer value = %q after ctrl+t, want unchanged", next.composer.Value())
	}
}

// TestCtrlJIsDisabled 验证移除换行绑定后 ctrl+j 不会修改输入框内容。
func TestCtrlJIsDisabled(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("first")
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
	next, ok := updated.(*model)
	if !ok {
		t.Fatalf("updated model type = %T, want *model", updated)
	}
	if value := next.composer.Value(); value != "first" {
		t.Fatalf("composer value = %q after ctrl+j, want unchanged", value)
	}
}

// TestAltEnterInsertsNewline 验证 alt+enter 只换行，不触发发送。
func TestAltEnterInsertsNewline(t *testing.T) {
	current := testModel(t)
	current.composer.SetValue("first")
	current.composer.CursorEnd()

	updated, _ := current.Update(tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	next, ok := updated.(*model)
	if !ok {
		t.Fatalf("updated model type = %T, want *model", updated)
	}
	if value := next.composer.Value(); value != "first\n" {
		t.Fatalf("composer value = %q after alt+enter, want newline", value)
	}
}

// TestWelcomeAndComposerStayEnglish 验证非选中区域保留英文界面骨架。
func TestWelcomeAndComposerStayEnglish(t *testing.T) {
	current := testModel(t)

	welcome := ansi.Strip(current.welcomeView(80))
	if !strings.Contains(welcome, "A lightweight coding agent written in Go.") {
		t.Fatalf("welcome = %q, want English subtitle", welcome)
	}
	if !strings.Contains(current.composer.Placeholder, "Ask egent to do something") {
		t.Fatalf(
			"composer placeholder = %q, want English prompt",
			current.composer.Placeholder,
		)
	}
}

// TestRunningStatusShowsScramble 验证运行状态行左侧显示乱码动画。
func TestRunningStatusShowsScramble(t *testing.T) {
	current := testModel(t)
	current.running = true
	current.startedAt = time.Now()
	current.relayout()

	mark := runningStatusMark(current, 3*time.Second)
	status := ansi.Strip(current.statusLineView())
	if !strings.Contains(status, mark) {
		t.Fatalf("status line = %q, want running state with elapsed %q", status, mark)
	}
	// 跨过入场阶段：新列先显示占位点，跳过之后才轮到乱码字形。
	current.runStep = current.stepStartStep +
		scrambleMaxColumns*scrambleBirthInterval + 1
	status = strings.TrimLeft(ansi.Strip(current.statusLineView()), " ")
	runes := []rune(status)
	prefix := runes[:min(len(runes), scrambleIdleColumnsFor(current.width))]
	for _, glyph := range prefix {
		if strings.ContainsRune(". ", glyph) {
			continue
		}
		if !strings.ContainsRune(string(scrambleGlyphs), glyph) {
			t.Fatalf("status line = %q, want scramble glyphs", status)
		}
	}
	if frame := ansi.Strip(current.composerFrame()); strings.Contains(frame, mark) {
		t.Fatalf("composer frame = %q, want status outside the border", frame)
	}
}

// TestInjectedSubagentMessageAppearsInTranscript 验证子代理在运行中发回的消息
// 会显示在父会话 transcript 中，而不是被当成普通用户输入忽略。
func TestInjectedSubagentMessageAppearsInTranscript(t *testing.T) {
	current := testModel(t)
	message := domain.Message{
		ID:   "subagent-message",
		Role: domain.RoleUser,
		Source: domain.MessageSource{
			Kind:        domain.MessageSourceSubagent,
			ChildTurnID: "child-turn",
		},
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "子代理进度：已完成第一项"},
		},
	}
	current.pendingSteers = []pendingSteer{{
		display: "用户插话",
		text:    "用户插话",
		turnID:  "turn-1",
	}}
	current.handleSessionEvent(sessionEvent(
		"turn-1",
		1,
		domain.TurnEvent{
			Type:    domain.EventInputInjected,
			Message: &message,
		},
	))

	if len(current.pendingSteers) != 1 {
		t.Fatalf(
			"pending steers = %d, want the user steer untouched",
			len(current.pendingSteers),
		)
	}
	transcript := plainTranscript(current)
	if !strings.Contains(transcript, "子代理进度：已完成第一项") {
		t.Fatalf("transcript = %q, want injected subagent message", transcript)
	}
	if !strings.Contains(transcript, "subagent") {
		t.Fatalf("transcript = %q, want subagent marker", transcript)
	}
}

// TestTurnStartedRendersAgentInputOnly 验证轮次开始事件带来的输入里，只有前端
// 没参与过的 Agent 来源会建块；用户自己提交的输入在提交时已经回显，不能再加一块。
func TestTurnStartedRendersAgentInputOnly(t *testing.T) {
	current := testModel(t)
	agentInput := domain.Message{
		ID:   "agent-input",
		Role: domain.RoleUser,
		Source: domain.MessageSource{
			Kind:        domain.MessageSourceSubagent,
			ChildTurnID: "child-turn",
		},
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "子代理迟到的报告"},
		},
	}
	userInput := domain.Message{
		ID:     "user-input",
		Role:   domain.RoleUser,
		Source: domain.MessageSource{Kind: domain.MessageSourceUser},
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "我自己提交的输入"},
		},
	}

	current.handleSessionEvent(sessionEvent(
		"turn-2",
		0,
		domain.TurnEvent{
			Type:        domain.EventTurnStarted,
			NewMessages: []domain.Message{agentInput, userInput},
		},
	))

	transcript := plainTranscript(current)
	if !strings.Contains(transcript, "子代理迟到的报告") {
		t.Fatalf("transcript = %q, want agent input rendered", transcript)
	}
	if strings.Contains(transcript, "我自己提交的输入") {
		t.Fatalf("transcript = %q, user input must not be echoed twice", transcript)
	}
}
