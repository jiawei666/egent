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
}

// frameSnapshotCases 是需要固定在测试里的界面尺寸。
var frameSnapshotCases = []frameSnapshotCase{
	{name: "wide", width: 96, height: 30},
	{name: "narrow", width: 44, height: 24},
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
	current.addPendingSteer("Run the retry tests again once this step ends.", "Run the retry tests again once this step ends.", nil)
	current.addNotice("Context compacted", "notice:1")
	current.addUserBlock("Show the diff for the retry path.", "")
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
			ui := frameModel(t, current.width, current.height)
			got := normalizeFrameText(ansi.Strip(ui.viewBase()))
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
		ui := frameModel(t, current.width, current.height)
		cells := parseFrameCells(ui.viewBase(), foreground, background)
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
