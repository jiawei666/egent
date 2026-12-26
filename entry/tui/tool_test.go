package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Test工具调用行显示参数 锁住工具行的展示契约：协议给出 arguments_json 后，
// 调用行必须带上路径或命令；只剩工具名就等于没展示这次调用做了什么。
func Test工具调用行显示参数(t *testing.T) {
	m := model{theme: newTheme()}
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
}
