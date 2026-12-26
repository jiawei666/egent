package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// Test工具块显示参数与文件改动 锁住工具块的展示契约：调用行带上协议给出的
// 路径或命令，结果有文件改动时直接铺 diff、右侧给出增删统计，且行宽不超过终端。
func Test工具块显示参数与文件改动(t *testing.T) {
	m := model{theme: newTheme()}

	t.Run("调用行显示参数", func(t *testing.T) {
		cases := []struct {
			name      string
			arguments string
			want      string
		}{
			{name: "read", arguments: `{"path":"docs/architecture.md"}`, want: "path=docs/architecture.md"},
			{name: "bash", arguments: `{"command":"go test ./..."}`, want: "command=go test ./..."},
		}
		for _, current := range cases {
			rendered := ansi.Strip(m.toolSignature(
				current.name,
				parseToolViewArguments(json.RawMessage(current.arguments)),
			))
			if !strings.Contains(rendered, current.want) {
				t.Errorf("%s 调用行 = %q，期望包含 %q", current.name, rendered, current.want)
			}
		}

		// 参数缺失时退化成只有工具名，不渲染空的键值对。
		empty := ansi.Strip(m.toolSignature("read", parseToolViewArguments(nil)))
		if strings.Contains(empty, "path=") {
			t.Errorf("空参数仍渲染了键值对：%q", empty)
		}
	})

	t.Run("结果渲染文件改动", func(t *testing.T) {
		current := &block{toolResult: &egentv2.ToolResult{
			Content: "Successfully replaced 1 block(s) in a.go.",
			FileChanges: []*egentv2.FileChange{{
				Path:         "a.go",
				Kind:         egentv2.FileChangeKind_FILE_CHANGE_KIND_UPDATED,
				UnifiedDiff:  "@@ -1,2 +1,2 @@\n context\n-old\n+new\n",
				AddedLines:   1,
				RemovedLines: 1,
			}},
		}}

		lines := m.renderToolBody(current, 80, "")
		for _, line := range lines {
			if width := ansi.StringWidth(line); width > 80 {
				t.Errorf("diff 行宽 %d 超过终端宽度：%q", width, ansi.Strip(line))
			}
		}
		body := ansi.Strip(strings.Join(lines, "\n"))
		if !strings.Contains(body, "context") {
			t.Errorf("结果正文 = %q，期望包含上下文行", body)
		}
		if !strings.Contains(body, "− old") || !strings.Contains(body, "+ new") {
			t.Errorf("结果正文 = %q，期望包含删除行与新增行", body)
		}
		meta := ansi.Strip(m.toolRowMeta(current))
		if !strings.Contains(meta, "+1") || !strings.Contains(meta, "−1") {
			t.Errorf("工具行右侧 = %q，期望包含 +1 与 −1 的改动统计", meta)
		}
	})
}
