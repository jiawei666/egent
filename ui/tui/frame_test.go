package tui

import (
	"flag"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// updateFrames 控制是否重写帧快照文件。
var updateFrames = flag.Bool(
	"update-frames",
	false,
	"重写 ui/tui/testdata/frames 下的界面帧快照",
)

// frameCompletedAt 是帧快照里固定的完成时刻，避免时间戳漂移。
var frameCompletedAt = time.Date(2026, 12, 1, 23, 31, 0, 0, time.Local)

// frameSnapshotCase 是一个帧快照场景。
type frameSnapshotCase struct {
	// name 是场景名称，同时用作快照文件名。
	name string
	// width 是终端宽度。
	width int
	// height 是终端高度。
	height int
	// switcher 表示场景打开会话切换器。
	switcher bool
	// locked 表示场景里会话被其他进程占用、输入框封锁。
	locked bool
	// creating 表示场景处于新建会话的目录输入状态。
	creating bool
	// help 表示场景打开了帮助面板。
	help bool
}

// frameSnapshotCases 是需要固定在测试里的界面尺寸。
var frameSnapshotCases = []frameSnapshotCase{
	{name: "wide", width: 96, height: 30},
	{name: "narrow", width: 44, height: 24},
	{name: "switcher", width: 96, height: 30, switcher: true},
	{name: "switcher-narrow", width: 44, height: 24, switcher: true},
	{name: "locked", width: 96, height: 30, locked: true},
	{name: "new-session", width: 96, height: 30, creating: true},
	{name: "help", width: 96, height: 30, help: true},
	{name: "help-narrow", width: 44, height: 24, help: true},
}

// frameModel 构造带代表性内容的界面，用于帧快照和帧图片。
func frameModel(t *testing.T, width int, height int) *model {
	t.Helper()
	forceTrueColor(t)
	dark := lipgloss.HasDarkBackground()
	lipgloss.SetHasDarkBackground(true)
	t.Cleanup(func() {
		lipgloss.SetHasDarkBackground(dark)
	})

	current := testModel(t)
	current.width = width
	current.height = height
	current.modelName = "deepseek-v4.1-flash"
	current.contextWindow = 128_000
	current.contextUsedTokens = 40_000
	current.gitBranch = "main"
	current.completedElapsed = 5 * time.Second
	current.completedAt = frameCompletedAt

	current.addUserBlock("Summarize how the middleware chain wraps a step.", "")
	current.addBlock(&block{
		key:  "assistant:1",
		kind: blockAssistant,
		text: "## Plan\n\n" +
			"- read `agent/react.go`\n" +
			"- run `go test ./agent`\n\n" +
			"中间件按注册顺序由外向内包装，**每次步骤**调用一次。\n\n" +
			"| 层 | 作用 |\n" +
			"| --- | --- |\n" +
			"| Step | 包住模型与工具调用 |\n" +
			"| Model | 统一重试与重试事件 |\n",
		revision: 1,
	})
	// 一段工具批次 + 一段 diff，用于固定树形渲染与 diff 配色。
	current.addBlock(&block{
		key:           "tool:1:read",
		kind:          blockTool,
		turnID:        "turn-1",
		toolName:      "read",
		toolArguments: []byte(`{"path":"agent/react.go"}`),
		toolResult: &domain.ToolResult{
			Content: strings.Join([]string{
				"func (a *ReActAgent) run(ctx context.Context) error {",
				"\tfor {",
				"\t\tcall := a.model.Generate(ctx)",
				"\t\ta.steps = append(a.steps, call)",
				"\t}",
			}, "\n"),
		},
		startedAt:  frameCompletedAt.Add(-2 * time.Second),
		finishedAt: frameCompletedAt.Add(-1900 * time.Millisecond),
		revision:   1,
	})
	current.addBlock(&block{
		key:           "tool:1:edit",
		kind:          blockTool,
		turnID:        "turn-1",
		toolName:      "edit",
		toolArguments: []byte(`{"path":"agent/react.go"}`),
		toolResult: &domain.ToolResult{
			FileChanges: []domain.FileChange{{
				Path: "agent/react.go",
				Kind: domain.FileChangeUpdated,
				UnifiedDiff: strings.Join([]string{
					"@@ -116,2 +116,6 @@",
					" \tfor {",
					"-\t\tcall := a.model.Generate(ctx)",
					"+\t\tcall, err := a.model.Generate(ctx)",
					"+\t\tif err != nil {",
					"+\t\t\treturn err",
					"+\t\t}",
					" \t}",
				}, "\n"),
				AddedLines:   4,
				RemovedLines: 1,
			}},
		},
		startedAt:  frameCompletedAt.Add(-1500 * time.Millisecond),
		finishedAt: frameCompletedAt.Add(-700 * time.Millisecond),
		revision:   1,
	})
	current.addPendingSteer("Run the retry tests again once this step ends.", "Run the retry tests again once this step ends.", nil)
	current.addNotice("Context compacted", "notice:1")
	current.addUserBlock("Show the diff for the retry path.", "")
	current.relayout()
	return current
}

// frameCaseModel 按快照场景构造界面。
func frameCaseModel(t *testing.T, current frameSnapshotCase) *model {
	t.Helper()
	if current.switcher {
		return frameSwitcherModel(t, current.width, current.height)
	}
	ui := frameModel(t, current.width, current.height)
	if current.locked {
		ui.occupancy = runtime.SessionOccupancy{Held: true, PID: 4242}
		ui.relayout()
	}
	if current.creating {
		ui.switcherOpen = true
		ui.beginNewSession()
		ui.relayout()
	}
	if current.help {
		ui.helpVisible = true
		ui.relayout()
	}
	return ui
}

// frameSwitcherModel 构造打开会话切换器的界面，用于固定切换面板排版。
//
// 会话时间落在与当天不同的日期上，时间标签固定显示月日，快照不会随运行
// 日期漂移。
func frameSwitcherModel(t *testing.T, width int, height int) *model {
	current := frameModel(t, width, height)
	current.workingDirectory = "/tmp/egent-test"
	current.sessionID = "session-current"
	current.switcherOpen = true
	current.switcherEntries = []runtime.SessionEntry{
		{
			Session: domain.Session{
				ID:         "session-current",
				Title:      "接入会话切换器",
				TurnCount:  6,
				WorkingDir: "/tmp/egent-test",
				UpdatedAt:  time.Date(2025, 3, 14, 9, 20, 0, 0, time.Local),
			},
			Status: runtime.TurnRunning,
		},
		{
			Session: domain.Session{
				ID:         "session-other",
				Title:      "修复 SQLITE_BUSY 重试",
				TurnCount:  11,
				WorkingDir: "/tmp/egent-test",
				UpdatedAt:  time.Date(2025, 3, 13, 19, 2, 0, 0, time.Local),
			},
		},
		{
			Session: domain.Session{
				ID:         "session-notes",
				Title:      "整理周报与结论",
				TurnCount:  2,
				WorkingDir: "/tmp/notes",
				UpdatedAt:  time.Date(2025, 3, 12, 9, 12, 0, 0, time.Local),
			},
			Status: runtime.TurnRunning,
		},
	}
	current.switcherSelectionID = "session-other"
	current.relayout()
	return current
}

// TestFrameSnapshot 用整帧纯文本快照固定界面布局。
//
// 快照只比对去掉 ANSI 样式后的文本，配色由 TestFrameSurfaceColors 和帧图片
// 负责；需要更新时运行 go test ./ui/tui -update-frames。
func TestFrameSnapshot(t *testing.T) {
	for _, current := range frameSnapshotCases {
		t.Run(current.name, func(t *testing.T) {
			ui := frameCaseModel(t, current)
			got := normalizeFrameText(ansi.Strip(ui.frameView()))
			path := filepath.Join("testdata", "frames", current.name+".txt")
			if *updateFrames {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create snapshot directory: %v", err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatalf("write snapshot: %v", err)
				}
				return
			}
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read snapshot %s: %v", path, err)
			}
			if want := normalizeFrameText(string(saved)); got != want {
				t.Fatalf(
					"frame %s mismatch\n--- got ---\n%s\n--- want ---\n%s",
					current.name, got, want,
				)
			}
		})
	}
}

// TestFrameSurfaceColors 验证用户输入块的底色是贴近终端背景的薄层。
func TestFrameSurfaceColors(t *testing.T) {
	ui := frameModel(t, 96, 30)
	rendered := ui.renderUserBlock(&block{
		kind: blockUser,
		text: "surface probe",
	}, 60)
	style := lastSGRBefore(rendered, "surface probe")
	if !strings.Contains(style, "48;2;") {
		t.Fatalf("user block style = %q, want a truecolor background", style)
	}
	if !strings.Contains(style, "38;2;") {
		t.Fatalf("user block style = %q, want a truecolor foreground", style)
	}
	if strings.Contains(rendered, "\x1b[7m") {
		t.Fatalf("user block = %q, want no reverse video", rendered)
	}
}

// TestDumpFramePNG 把界面帧导出为 PNG，供人工和 Agent 目视检查。
//
// 默认跳过，设置 EGENT_TUI_FRAME_DIR 后输出到该目录。
func TestDumpFramePNG(t *testing.T) {
	directory := os.Getenv("EGENT_TUI_FRAME_DIR")
	if directory == "" {
		t.Skip("set EGENT_TUI_FRAME_DIR to export frame images")
	}
	foreground := hexToRGBA(t, currentPalette().text)
	background := hexToRGBA(t, terminalBackground())

	for _, current := range frameSnapshotCases {
		ui := frameCaseModel(t, current)
		cells := parseFrameCells(ui.frameView(), foreground, background)
		path := filepath.Join(directory, current.name+".png")
		writeFramePNG(t, path, cells)
		t.Logf("frame image written: %s", path)
	}
}

// hexToRGBA 把十六进制颜色解析为 RGBA 值。
func hexToRGBA(t *testing.T, value string) color.RGBA {
	t.Helper()
	red, green, blue, ok := parseHexColor(value)
	if !ok {
		t.Fatalf("parse color %q", value)
	}
	return color.RGBA{uint8(red), uint8(green), uint8(blue), 0xFF}
}

// normalizeFrameText 去掉每行尾随空白并统一换行，避免快照比较受填充空格影响。
func normalizeFrameText(value string) string {
	lines := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	for index := range lines {
		lines[index] = strings.TrimRight(lines[index], " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}
