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
