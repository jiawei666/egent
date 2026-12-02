package tui

import "testing"

// TestToolActivityTitleUsesEGENTLanguage 验证工具标题使用统一的中文操作语汇。
func TestToolActivityTitleUsesEGENTLanguage(t *testing.T) {
	testCases := []struct {
		// name 是工具名称。
		name string
		// arguments 是工具展示参数。
		arguments toolViewArguments
		// title 是期望的中文标题。
		title string
		// detail 是期望的副标题。
		detail string
	}{
		{
			name:      "skill",
			arguments: toolViewArguments{Name: "egent-npm-release"},
			title:     "加载技能",
			detail:    "egent-npm-release",
		},
		{
			name:   "mcp__github__create_issue",
			title:  "调用 MCP",
			detail: "github/create_issue",
		},
		{
			name:      "read",
			arguments: toolViewArguments{Path: "main.go"},
			title:     "读取 main.go",
		},
		{
			name:      "bash",
			arguments: toolViewArguments{Command: "go test ./..."},
			title:     "执行命令",
			detail:    "$ go test ./...",
		},
		{
			name:      "edit",
			arguments: toolViewArguments{Path: "main.go"},
			title:     "改动 main.go",
		},
		{
			name:      "write",
			arguments: toolViewArguments{Path: "notes.md"},
			title:     "写入 notes.md",
		},
		{
			name:      "grep",
			arguments: toolViewArguments{Path: "src", Pattern: "TODO"},
			title:     "在 src 搜索 “TODO”",
		},
		{
			name:      "find",
			arguments: toolViewArguments{Pattern: "*.go"},
			title:     "查找 “*.go”",
		},
		{
			name:      "ls",
			arguments: toolViewArguments{Path: "src"},
			title:     "列出 src",
		},
		{
			name:  "subagent",
			title: "启动子代理",
		},
		{
			name:      "send_message",
			arguments: toolViewArguments{Target: "child-1"},
			title:     "通知子代理",
			detail:    "child-1",
		},
		{
			name:      "send_message",
			arguments: toolViewArguments{Target: "parent"},
			title:     "通知主代理",
		},
		{
			name:      "close_subagent",
			arguments: toolViewArguments{ChildTurnID: "child-1"},
			title:     "关闭子代理",
			detail:    "child-1",
		},
		{
			name:  "",
			title: "工具",
		},
	}

	for _, testCase := range testCases {
		title, detail := toolActivityTitle(testCase.name, testCase.arguments)
		if title != testCase.title || detail != testCase.detail {
			t.Fatalf(
				"toolActivityTitle(%q) = %q, %q; want %q, %q",
				testCase.name,
				title,
				detail,
				testCase.title,
				testCase.detail,
			)
		}
	}
}
