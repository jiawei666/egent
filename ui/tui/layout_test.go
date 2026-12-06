package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// composerBottomLeft 是输入卡片左下角。
//
// 固定栏按剩余高度从上方裁，卡片底边永远保留；用它确认输入卡片还在屏幕内。
const composerBottomLeft = "╰"

// frameLayoutCase 描述一种界面状态，用于核对整帧与终端尺寸一致。
type frameLayoutCase struct {
	// name 是场景名称。
	name string
	// apply 在基础界面上改动状态。
	apply func(m *model)
}

// frameLayoutCases 覆盖固定栏行数会变化的几种状态。
//
// 固定栏（状态行、面板、输入卡片）比视口更容易长过终端；这里把会改变它
// 行数的状态都列出来，包括小窗口里被裁掉的那几种。
var frameLayoutCases = []frameLayoutCase{
	{name: "idle", apply: func(m *model) {}},
	{name: "running", apply: func(m *model) {
		m.running = true
		m.startedAt = time.Now().Add(-time.Minute)
	}},
	{name: "completed", apply: func(m *model) {
		m.completedElapsed = 5 * time.Second
		m.completedAt = time.Now()
	}},
	{name: "queued", apply: func(m *model) {
		m.queuedCount = 3
	}},
	{name: "pending-steer", apply: func(m *model) {
		m.pendingSteers = []pendingSteer{{text: "先看第 2 批的结果"}}
	}},
	{name: "multi-line-draft", apply: func(m *model) {
		m.composer.SetValue(strings.Join([]string{
			"第一行", "第二行", "第三行", "第四行",
		}, "\n"))
	}},
	{name: "help", apply: func(m *model) {
		m.helpVisible = true
	}},
	{name: "switcher", apply: func(m *model) {
		m.switcherOpen = true
		m.switcherEntries = []runtime.SessionEntry{
			{Session: domain.Session{ID: "session-test", TurnCount: 1, Title: "当前会话"}},
			{Session: domain.Session{ID: "session-a", TurnCount: 2, Title: "另一个会话"}},
		}
		m.ensureSwitcherSelection()
	}},
	{name: "slash-menu", apply: func(m *model) {
		m.composer.SetValue("/")
		m.syncSlashMenu()
	}},
}

// TestFrameFitsTerminal 验证任何状态下整帧都正好一屏。
//
// 超出终端高度会让终端滚屏，渲染器随后按自己的行号挪光标就和屏幕对不上：
// 上一帧的残影会留在屏幕上，输入卡片被画两遍。
func TestFrameFitsTerminal(t *testing.T) {
	sizes := [][2]int{
		{96, 30}, {120, 40}, {160, 50}, {44, 24}, {80, 12}, {60, 8}, {30, 6},
	}
	for _, size := range sizes {
		for _, current := range frameLayoutCases {
			ui := testModel(t)
			ui.width = size[0]
			ui.height = size[1]
			ui.relayout()
			// 足够长的历史，让视口撑满并处于跟随底部状态。
			for index := 0; index < 6; index++ {
				ui.addUserBlock(fmt.Sprintf("问题 %d：检查第 %d 批的状态", index, index), "")
			}
			current.apply(ui)
			ui.relayout()

			frame := ui.View()
			lines := strings.Split(frame, "\n")
			if len(lines) != size[1] {
				t.Fatalf(
					"%dx%d %s: frame lines = %d, want %d",
					size[0], size[1], current.name, len(lines), size[1],
				)
			}
			for index, line := range lines {
				if width := ansi.StringWidth(line); width > size[0] {
					t.Fatalf(
						"%dx%d %s: line %d width = %d: %q",
						size[0], size[1], current.name, index, width,
						ansi.Strip(line),
					)
				}
			}
			// 固定栏被裁时输入卡片必须还在：它是最该留在屏幕上的那一块。
			if !strings.Contains(ansi.Strip(frame), composerBottomLeft) {
				t.Fatalf(
					"%dx%d %s: composer missing from frame: %q",
					size[0], size[1], current.name, ansi.Strip(frame),
				)
			}
		}
	}
}

// TestStatusLineFitsWidth 验证状态行始终是单行且不超出给定宽度。
func TestStatusLineFitsWidth(t *testing.T) {
	states := []struct {
		name  string
		apply func(m *model)
	}{
		{name: "starting", apply: func(m *model) {
			m.running = true
			m.starting = true
			m.startedAt = time.Now()
		}},
		{name: "running", apply: func(m *model) {
			m.running = true
			m.startedAt = time.Now().Add(-time.Minute)
		}},
		{name: "compacting", apply: func(m *model) {
			m.running = true
			m.compacting = true
			m.startedAt = time.Now()
		}},
		{name: "queued", apply: func(m *model) {
			m.queuedCount = 3
		}},
		{name: "completed", apply: func(m *model) {
			m.completedElapsed = 4 * time.Second
			m.completedAt = time.Now()
		}},
		{name: "retry", apply: func(m *model) {
			m.running = true
			m.startedAt = time.Now()
			m.modelRetry = &domain.ModelRetry{
				Attempt:     2,
				MaxAttempts: 3,
				Delay:       time.Second,
				Err:         fmt.Errorf("unexpected EOF"),
			}
		}},
	}
	for width := 20; width <= 200; width++ {
		for _, state := range states {
			ui := testModel(t)
			ui.width = width
			ui.height = 40
			state.apply(ui)
			// 乱码动画每帧宽度都在变，多走几帧才能覆盖展开和回落两端。
			for step := 0; step < 40; step++ {
				ui.runStep++
				ui.advanceThinking()
				line := ui.statusLineView()
				if line == "" {
					continue
				}
				if strings.Contains(line, "\n") {
					t.Fatalf(
						"%s width %d: status line spans lines: %q",
						state.name, width, ansi.Strip(line),
					)
				}
				if got := ansi.StringWidth(line); got > width {
					t.Fatalf(
						"%s width %d step %d: status width = %d: %q",
						state.name, width, step, got, ansi.Strip(line),
					)
				}
			}
		}
	}
}

// TestHelpPanelClippedOnShortTerminal 验证帮助面板比终端还高时整帧仍然一屏，
// 输入卡片保留在屏幕内。
func TestHelpPanelClippedOnShortTerminal(t *testing.T) {
	ui := testModel(t)
	ui.width = 80
	ui.height = 12
	ui.relayout()
	ui.addUserBlock("检查一下批次进度", "")
	ui.helpVisible = true
	ui.relayout()

	frame := ansi.Strip(ui.View())
	if lines := strings.Split(frame, "\n"); len(lines) != ui.height {
		t.Fatalf("frame lines = %d, want %d", len(lines), ui.height)
	}
	if !strings.Contains(frame, composerBottomLeft) {
		t.Fatalf("frame = %q, want composer kept", frame)
	}
	if lipglossHeight := len(strings.Split(ui.chrome, "\n")); lipglossHeight > ui.height-1 {
		t.Fatalf("chrome lines = %d, want at most %d", lipglossHeight, ui.height-1)
	}
}

// TestShortTranscriptKeepsComposerAtBottom 验证历史不足一屏时固定栏仍贴着
// 屏幕底部：多出来的空行留在视口内部，整帧不以空行结尾。
//
// 空行若补在固定栏下方，整帧会以换行结束，终端随之上滚一行，渲染器下一帧
// 的行号就和屏幕错位，残影留在屏幕上。
func TestShortTranscriptKeepsComposerAtBottom(t *testing.T) {
	for _, size := range [][2]int{{96, 30}, {44, 24}, {120, 40}} {
		ui := testModel(t)
		ui.width, ui.height = size[0], size[1]
		ui.relayout()
		ui.addBlock(&block{
			key:  "short-history",
			kind: blockAssistant,
			text: "短历史",
		})
		ui.relayout()

		frame := ui.View()
		lines := strings.Split(ansi.Strip(frame), "\n")
		if len(lines) != size[1] {
			t.Fatalf(
				"%dx%d: frame lines = %d, want %d",
				size[0], size[1], len(lines), size[1],
			)
		}
		if !strings.Contains(lines[len(lines)-1], textContextUsageLabel) {
			t.Fatalf(
				"%dx%d: last frame line = %q, want the composer footer",
				size[0], size[1], lines[len(lines)-1],
			)
		}
		// 视口补的空行不能出现在固定栏下方。
		if got := ui.viewport.Height; got+ui.chromeLines() != size[1] {
			t.Fatalf(
				"%dx%d: viewport rows %d + chrome lines %d != %d",
				size[0], size[1], got, ui.chromeLines(), size[1],
			)
		}
		if strings.HasSuffix(frame, "\n") {
			t.Fatalf("%dx%d: frame ends with a newline", size[0], size[1])
		}
	}
}

// TestTinyTerminalKeepsChromeOnly 验证终端只剩一两行时整帧仍然是屏幕高度：
// 历史让位，固定栏最底部（输入卡片）保留。
func TestTinyTerminalKeepsChromeOnly(t *testing.T) {
	for height := 1; height <= 3; height++ {
		ui := testModel(t)
		ui.width, ui.height = 40, height
		ui.relayout()
		ui.addUserBlock("历史内容", "")
		ui.relayout()

		frame := ui.View()
		lines := strings.Split(frame, "\n")
		if len(lines) != height {
			t.Fatalf(
				"height %d: frame lines = %d, want %d",
				height, len(lines), height,
			)
		}
	}
}

// frameInvariantCase 描述一种需要核对整帧几何的界面状态。
type frameInvariantCase struct {
	// name 是场景名称。
	name string
	// apply 在界面上改动状态，返回后 test 会 relayout。
	apply func(m *model)
}

// TestFrameInvariants 验证任何状态下整帧都是「正好一屏、每行不超宽、不以
// 换行结尾」。
//
// 这三条是渲染器增量重画的前提：整帧比屏幕高，终端会从顶部丢掉一行；某行比
// 终端宽，终端会把它折成两行；整帧以换行结尾，终端会多滚一行。任何一种都会让
// 渲染器下一帧按行号写到错位的行上，屏幕上于是出现历史文本跑进固定栏、输入框
// 边框缺一半、固定块整段消失这类残影。
func TestFrameInvariants(t *testing.T) {
	long := strings.Repeat("中文内容中文内容中文内容中文内容", 12)
	states := []frameInvariantCase{
		{name: "welcome", apply: func(m *model) {}},
		{name: "long-history", apply: func(m *model) {
			for index := 0; index < 20; index++ {
				m.addBlock(&block{
					key:  fmt.Sprintf("history-%d", index),
					kind: blockAssistant,
					text: long,
				})
			}
		}},
		{name: "markdown-table", apply: func(m *model) {
			m.addBlock(&block{
				key:  "table",
				kind: blockAssistant,
				text: "| 列 | 说明 |\n| --- | --- |\n| " + long + " | " + long + " |\n",
			})
		}},
		{name: "wide-glyphs", apply: func(m *model) {
			m.addUserBlock("emoji 👨‍👩‍👧‍👦 ❤️ ⚠️ 🇨🇳 中文\u0301 "+long, "")
		}},
		{name: "running", apply: func(m *model) {
			m.running = true
			m.startedAt = time.Now().Add(-time.Minute)
		}},
		{name: "running-with-steer", apply: func(m *model) {
			m.running = true
			m.startedAt = time.Now().Add(-time.Minute)
			m.pendingSteers = []pendingSteer{{text: long}}
			m.queuedCount = 3
		}},
		{name: "multi-line-draft", apply: func(m *model) {
			m.composer.SetValue(strings.Join([]string{
				long, long, long, long, long, long, long, long, long, long, long,
			}, "\n"))
		}},
		{name: "help", apply: func(m *model) {
			m.helpVisible = true
		}},
		{name: "slash-menu", apply: func(m *model) {
			m.composer.SetValue("/")
			m.syncSlashMenu()
		}},
		{name: "locked", apply: func(m *model) {
			m.occupancy = runtime.SessionOccupancy{Held: true, PID: 4242}
		}},
		{name: "tool-block", apply: func(m *model) {
			m.addBlock(&block{
				key:           "tool",
				kind:          blockTool,
				toolName:      "bash",
				toolArguments: []byte(`{"command":"` + long + `"}`),
				toolResult:    &domain.ToolResult{Content: long},
				revision:      1,
			})
		}},
		{name: "scrolled-up", apply: func(m *model) {
			for index := 0; index < 20; index++ {
				m.addBlock(&block{
					key:  fmt.Sprintf("scroll-%d", index),
					kind: blockAssistant,
					text: long,
				})
			}
			m.viewport.ScrollUp(5)
		}},
	}
	for _, size := range [][2]int{{160, 50}, {120, 36}, {100, 30}, {80, 24}, {44, 24}, {30, 8}, {20, 4}} {
		for _, state := range states {
			ui := testModel(t)
			ui.width, ui.height = size[0], size[1]
			ui.relayout()
			state.apply(ui)
			ui.relayout()
			for step := 0; step < 3; step++ {
				ui.runStep++
				ui.advanceThinking()
				ui.relayout()
			}

			frame := ui.View()
			if strings.HasSuffix(frame, "\n") {
				t.Fatalf(
					"%dx%d %s: frame ends with a newline",
					size[0], size[1], state.name,
				)
			}
			lines := strings.Split(frame, "\n")
			if len(lines) != size[1] {
				t.Fatalf(
					"%dx%d %s: frame lines = %d, want %d",
					size[0], size[1], state.name, len(lines), size[1],
				)
			}
			for index, line := range lines {
				if width := ansi.StringWidth(line); width > size[0] {
					t.Fatalf(
						"%dx%d %s: line %d width = %d: %q",
						size[0], size[1], state.name, index, width,
						ansi.Strip(line),
					)
				}
			}
		}
	}
}

// TestFrameStripsCursorMovingControls 验证整帧出口会清掉会挪光标的控制字符。
//
// 工具结果（pdftotext 之类的输出）天然带换页符和制表符：终端把 \f 当换行、
// \t 推到下一个制表位，一行因此占掉两行或多出几列，整帧被顶出屏幕后固定栏
// 就永远画不对了。
func TestFrameStripsCursorMovingControls(t *testing.T) {
	ui := testModel(t)
	ui.width, ui.height = 100, 24
	ui.relayout()
	ui.addBlock(&block{
		key:      "pdf-pages",
		kind:     blockTool,
		toolName: "bash",
		toolResult: &domain.ToolResult{Content: strings.Join([]string{
			"第3页：袁嘉炜｜男｜本科",
			"\f=== 第4页 ===",
			"技能\tGo\tPHP\tPython",
			"回车\r覆盖",
			"垂直\v制表\a警报",
		}, "\n")},
		revision: 1,
	})
	ui.relayout()

	for _, line := range strings.Split(ui.View(), "\n") {
		if strings.ContainsFunc(line, func(r rune) bool {
			return (r < 0x20 && r != 0x1b) || r == 0x7f
		}) {
			t.Fatalf("frame line still has a control character: %q", line)
		}
	}
}

// TestSanitizeFrameLine 验证控制字符的处理规则：制表符展开成空格，换页符
// 丢掉，样式序列原样保留。
func TestSanitizeFrameLine(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "form feed", input: "a\fb", want: "ab"},
		{name: "tab stops", input: "ab\tc", want: "ab      c"},
		{name: "tab at stop", input: "abcdefgh\tc", want: "abcdefgh        c"},
		{name: "carriage return", input: "a\rb", want: "ab"},
		{name: "bell", input: "a\ab", want: "ab"},
		{name: "del", input: "a\x7fb", want: "ab"},
		{name: "keeps sgr", input: "\x1b[31ma\x1b[0m\fb", want: "\x1b[31ma\x1b[0mb"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := sanitizeFrameLine(test.input); got != test.want {
				t.Fatalf("sanitizeFrameLine(%q) = %q, want %q",
					test.input, got, test.want)
			}
		})
	}
}

// TestHelpPanelAlignsWithComposer 验证帮助面板和输入卡片的左右边框对齐。
//
// 两者都是带边框的框：面板整个框要跟输入框保持同样的间隔，否则上下叠在
// 一起时左边会差一两格，看着像没对齐。
func TestHelpPanelAlignsWithComposer(t *testing.T) {
	for _, width := range []int{30, 40, 60, 80, 96, 120, 160, 200} {
		ui := testModel(t)
		ui.width, ui.height = width, 44
		ui.helpVisible = true
		ui.relayout()

		lines := strings.Split(ui.View(), "\n")
		corners := make([]int, 0, 2)
		for index, line := range lines {
			if strings.Contains(line, "╭") {
				corners = append(corners, index)
			}
		}
		if len(corners) < 2 {
			t.Fatalf("width %d: found %d box tops, want the help panel and the composer",
				width, len(corners))
		}
		panel := lines[corners[len(corners)-2]]
		composer := lines[corners[len(corners)-1]]
		if left, want := ansi.StringWidth(panel)-ansi.StringWidth(strings.TrimLeft(panel, " ")),
			ansi.StringWidth(composer)-ansi.StringWidth(strings.TrimLeft(composer, " ")); left != want {
			t.Fatalf("width %d: help left edge = %d, composer left edge = %d", width, left, want)
		}
		if got, want := ansi.StringWidth(panel), ansi.StringWidth(composer); got != want {
			t.Fatalf("width %d: help width = %d, composer width = %d", width, got, want)
		}
		if got := ansi.StringWidth(panel); got > width {
			t.Fatalf("width %d: help panel width = %d, overflows the terminal", width, got)
		}
	}
}
