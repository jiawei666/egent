package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// TestProgramStatusReportsIdleAndWorking 验证运行状态按空闲、运行两态上报。
func TestProgramStatusReportsIdleAndWorking(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := &serializedWriter{out: buffer}
	current := testModel(t)
	current.programStatus = newProgramStatusReporter(writer)

	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=idle") {
		t.Fatalf("report = %q, want idle state", got)
	}

	buffer.Reset()
	current.running = true
	current.startedAt = time.Now()
	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=working") {
		t.Fatalf("report = %q, want working state", got)
	}

	buffer.Reset()
	current.running = false
	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=idle") {
		t.Fatalf("report = %q, want idle after the turn ended", got)
	}
}

// TestProgramStatusSkipsUnchangedState 验证状态没变时不重复写序列。
func TestProgramStatusSkipsUnchangedState(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := &serializedWriter{out: buffer}
	current := testModel(t)
	current.programStatus = newProgramStatusReporter(writer)

	current.relayout()
	buffer.Reset()
	current.relayout()
	current.relayout()
	if buffer.Len() != 0 {
		t.Fatalf("report = %q, want no repeat for an unchanged state", buffer.String())
	}
}

// TestProgramStatusReportsCompactingAsWorking 验证压缩期间同样算在跑。
func TestProgramStatusReportsCompactingAsWorking(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := &serializedWriter{out: buffer}
	current := testModel(t)
	current.programStatus = newProgramStatusReporter(writer)
	current.relayout()
	buffer.Reset()

	current.compacting = true
	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=working") {
		t.Fatalf("report = %q, want working while compacting", got)
	}
}

// TestProgramStatusCoversTurnLifecycle 验证轮次事件推动状态往返。
func TestProgramStatusCoversTurnLifecycle(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := &serializedWriter{out: buffer}
	current := testModel(t)
	current.programStatus = newProgramStatusReporter(writer)
	current.relayout()
	buffer.Reset()

	current.handleSessionEvent(sessionEvent(
		"turn-1",
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnStarted,
			OccurredAt: time.Now(),
		},
	))
	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=working") {
		t.Fatalf("report = %q, want working after the turn started", got)
	}

	buffer.Reset()
	current.handleSessionEvent(sessionEvent(
		"turn-1",
		1,
		domain.TurnEvent{
			Type:       domain.EventTurnCompleted,
			OccurredAt: time.Now(),
		},
	))
	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=done") {
		t.Fatalf("report = %q, want done after the turn completed", got)
	}
}

// TestProgramStatusReportsErrorOnFailedTurn 验证轮次失败上报 error。
func TestProgramStatusReportsErrorOnFailedTurn(t *testing.T) {
	buffer := &bytes.Buffer{}
	current := testModel(t)
	current.programStatus = newProgramStatusReporter(&serializedWriter{out: buffer})
	current.programStatus.progressBar = true
	current.running = true
	current.relayout()
	buffer.Reset()

	current.handleSessionEvent(sessionEvent(
		"turn-1",
		0,
		domain.TurnEvent{
			Type:       domain.EventTurnFailed,
			OccurredAt: time.Now(),
			Err:        errors.New("model failed"),
		},
	))
	current.relayout()
	got := buffer.String()
	if !strings.Contains(got, "state=error") {
		t.Fatalf("report = %q, want error after the turn failed", got)
	}
	if !strings.Contains(got, "9;4;0") {
		t.Fatalf("report = %q, want the progress bar cleared", got)
	}
}

// TestFocusClearsTurnOutcome 验证回到窗口后 done 状态清成 idle。
func TestFocusClearsTurnOutcome(t *testing.T) {
	buffer := &bytes.Buffer{}
	current := testModel(t)
	current.programStatus = newProgramStatusReporter(&serializedWriter{out: buffer})
	current.programStatus.progressBar = true
	current.turnOutcome = programStateDone
	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=done") {
		t.Fatalf("report = %q, want done before focus returns", got)
	}

	buffer.Reset()
	updated, _ := current.Update(tea.FocusMsg{})
	current = updated.(*model)
	current.relayout()
	if got := buffer.String(); !strings.Contains(got, "state=idle") {
		t.Fatalf("report = %q, want idle once the user is back", got)
	}
}

// TestWindowTitleCarriesProjectName 验证窗口标题带项目目录名。
func TestWindowTitleCarriesProjectName(t *testing.T) {
	current := testModel(t)
	current.workingDirectory = "/Users/me/code/egent"
	if got := current.windowTitle(); got != "egent (egent)" {
		t.Fatalf("window title = %q, want project name", got)
	}

	current.workingDirectory = ""
	if got := current.windowTitle(); got != programStatusApp {
		t.Fatalf("window title = %q, want bare program name", got)
	}
}

// TestSupportsProgressBarDetectsTerminal 验证常见终端的进度条支持判断。
func TestSupportsProgressBarDetectsTerminal(t *testing.T) {
	cases := []struct {
		name        string
		environment []string
		want        bool
	}{
		{name: "iterm2", environment: []string{"TERM_PROGRAM=iTerm.app"}, want: true},
		{name: "iterm2 lc", environment: []string{"LC_TERMINAL=iTerm2"}, want: true},
		{name: "ghostty", environment: []string{"TERM_PROGRAM=ghostty"}, want: true},
		{name: "rio", environment: []string{"TERM_PROGRAM=Rio"}, want: true},
		{name: "windows terminal", environment: []string{"WT_SESSION=abc"}, want: true},
		{name: "apple terminal", environment: []string{"TERM_PROGRAM=Apple_Terminal"}, want: false},
		{name: "empty", environment: nil, want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := supportsProgressBar(testCase.environment); got != testCase.want {
				t.Fatalf("supportsProgressBar(%v) = %t, want %t",
					testCase.environment, got, testCase.want)
			}
		})
	}
}

// TestProgramStatusReportsProgressBar 验证进度条随运行状态起落。
func TestProgramStatusReportsProgressBar(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := &serializedWriter{out: buffer}
	reporter := newProgramStatusReporter(writer)
	reporter.progressBar = true

	reporter.reportProgressBar(true)
	if got := buffer.String(); !strings.Contains(got, "\x1b]9;4;3\x07") {
		t.Fatalf("sequence = %q, want indeterminate progress bar", got)
	}

	buffer.Reset()
	reporter.reportProgressBar(false)
	if got := buffer.String(); !strings.Contains(got, "\x1b]9;4;0\x07") {
		t.Fatalf("sequence = %q, want cleared progress bar", got)
	}

	buffer.Reset()
	reporter.reportProgressBar(false)
	if buffer.Len() != 0 {
		t.Fatalf("sequence = %q, want no repeat for an unchanged state", buffer.String())
	}
}

// TestProgressBarClearsResidualOnStartup 验证首次上报就清掉残留进度条。
//
// 终端标签页可能保留上一个进程留下的进度条，第一次上报即使是「空闲」
// 也必须写清除序列，否则会一直转圈。
func TestProgressBarClearsResidualOnStartup(t *testing.T) {
	buffer := &bytes.Buffer{}
	reporter := newProgramStatusReporter(&serializedWriter{out: buffer})
	reporter.progressBar = true

	reporter.reportProgressBar(false)
	if got := buffer.String(); !strings.Contains(got, "\x1b]9;4;0\x07") {
		t.Fatalf("sequence = %q, want a clearing sequence on the first report", got)
	}
}

// TestProgramStatusSkipsProgressBarWithoutSupport 验证不支持的终端不写序列。
func TestProgramStatusSkipsProgressBarWithoutSupport(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := &serializedWriter{out: buffer}
	reporter := newProgramStatusReporter(writer)
	reporter.progressBar = false

	reporter.reportProgressBar(true)
	if buffer.Len() != 0 {
		t.Fatalf("sequence = %q, want no progress bar without support", buffer.String())
	}
}

// TestBlurStopsCursorBlink 验证切走标签页后输入框失去焦点。
//
// 光标闪烁每秒两次重绘；后台标签一直有输出，终端会把它当成仍在运行，
// 标签页上就会一直转圈。
func TestBlurStopsCursorBlink(t *testing.T) {
	current := testModel(t)
	current.composer.Focus()
	if !current.composer.Focused() {
		t.Fatal("composer must start focused")
	}

	updated, command := current.Update(tea.BlurMsg{})
	current = updated.(*model)
	if current.composer.Focused() {
		t.Fatal("composer still focused after the tab lost focus")
	}
	if command != nil {
		t.Fatalf("blur command = %T, want no further blink", command())
	}

	updated, _ = current.Update(tea.FocusMsg{})
	current = updated.(*model)
	if !current.composer.Focused() {
		t.Fatal("composer must regain focus when the tab comes back")
	}
}

// TestSerializedWriterExposesTerminalFD 验证输出包装透传文件描述符。
//
// Bubble Tea 靠 Fd() 判断输出是不是终端；拿不到就永远不发窗口尺寸消息，
// 界面会一直停在启动文案。
func TestSerializedWriterExposesTerminalFD(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatalf("create temp file error = %v", err)
	}
	defer file.Close()

	writer := &serializedWriter{out: file, file: file}
	if got, want := writer.Fd(), file.Fd(); got != want {
		t.Fatalf("Fd() = %d, want %d", got, want)
	}

	var terminalFile term.File = writer
	if terminalFile.Fd() != file.Fd() {
		t.Fatalf("writer does not satisfy term.File")
	}
}

// TestSerializedWriterKeepsSequenceWhole 验证控制序列整条写入。
func TestSerializedWriterKeepsSequenceWhole(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := &serializedWriter{out: buffer}
	writer.writeSequence("\x1b]7501;state=idle:app=egent\x1b\\")

	got := buffer.String()
	if !strings.HasPrefix(got, "\x1b]7501;") || !strings.HasSuffix(got, "\x1b\\") {
		t.Fatalf("sequence = %q, want one complete OSC report", got)
	}
	if strings.Count(got, "\x1b]") != 1 {
		t.Fatalf("sequence = %q, want a single report", got)
	}
}

// TestCloseClearsProgressBar 验证退出前收起还在转的标签页进度条。
//
// 状态上报和进度条是两套独立的序列：只报 idle 不会让终端把进度条收掉，
// 进程退出后标签页上会留着一条一直转的进度条。
func TestCloseClearsProgressBar(t *testing.T) {
	buffer := &bytes.Buffer{}
	reporter := newProgramStatusReporter(&serializedWriter{out: buffer})
	reporter.progressBar = true
	reporter.reportProgressBar(true)

	current := testModel(t)
	current.programStatus = reporter
	current.running = true

	buffer.Reset()
	current.close()
	if got := buffer.String(); !strings.Contains(got, progressBarClear) {
		t.Fatalf("sequence = %q, want the progress bar cleared on exit", got)
	}
}

// TestSessionSwitchRetitlesWindow 验证切到别的项目目录后更新窗口标题。
//
// 切换器按工作目录分组，用户会在不同项目之间来回切；标题不跟着变的话，
// 并排的窗口分不清哪个是哪个。
func TestSessionSwitchRetitlesWindow(t *testing.T) {
	manager := runtime.NewManager()
	subscription, err := manager.SubscribeSession(context.Background(), "session-b")
	if err != nil {
		t.Fatalf("SubscribeSession() error = %v", err)
	}
	// 先关掉订阅，让切换后的等待立即结束，测试里不必真的跑事件循环。
	subscription.Close()

	current := testModel(t)
	current.client = &slashTestClient{manager: manager}
	current.workingDirectory = "/Users/me/code/old"
	current.sessionID = "session-old"
	t.Cleanup(current.close)

	updated, command := current.Update(sessionResumedMessage{
		snapshot: runtime.SessionSnapshot{
			Session: domain.Session{
				ID:         "session-b",
				Title:      "B",
				WorkingDir: "/Users/me/code/new",
			},
		},
		subscription: subscription,
		entry:        runtime.SessionEntry{Session: domain.Session{ID: "session-b"}},
		target:       resumeFromSwitcher,
	})
	current = updated.(*model)

	if got, want := current.windowTitle(), "egent (new)"; got != want {
		t.Fatalf("window title = %q, want %q", got, want)
	}
	if !hasWindowTitleCommand(t, command) {
		t.Fatal("session switch must retitle the terminal window")
	}
}

// hasWindowTitleCommand 报告批次命令里是否包含设置窗口标题的命令。
//
// Bubble Tea 的标题命令结果类型不导出，只能按类型名识别。
func hasWindowTitleCommand(t *testing.T, command tea.Cmd) bool {
	t.Helper()
	if command == nil {
		return false
	}
	message := command()
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, item := range batch {
			if item == nil {
				continue
			}
			if fmt.Sprintf("%T", item()) == "tea.setWindowTitleMsg" {
				return true
			}
		}
		return false
	}
	return fmt.Sprintf("%T", message) == "tea.setWindowTitleMsg"
}
