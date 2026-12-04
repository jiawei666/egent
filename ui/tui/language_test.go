package tui

import "testing"

// TestToolArgumentPairsUseCompactSignature 验证工具签名把参数压成
// key=value 形式，并为未知工具回落到字典序前三项。
func TestToolArgumentPairsUseCompactSignature(t *testing.T) {
	testCases := []struct {
		// name 是工具名称。
		name string
		// arguments 是工具展示参数。
		arguments toolViewArguments
		// want 是期望的键值对文本。
		want []string
	}{
		{
			name:      "read",
			arguments: toolViewArguments{Path: "main.go"},
			want:      []string{"path=main.go"},
		},
		{
			name:      "bash",
			arguments: toolViewArguments{Command: "go test ./..."},
			want:      []string{"command=go test ./..."},
		},
		{
			name:      "grep",
			arguments: toolViewArguments{Path: "src", Pattern: "TODO"},
			want:      []string{"pattern=TODO", "path=src"},
		},
		{
			name:      "skill",
			arguments: toolViewArguments{Name: "egent-npm-release"},
			want:      []string{"name=egent-npm-release"},
		},
		{
			name:      "send_message",
			arguments: toolViewArguments{Target: "parent"},
			want:      []string{"target=parent"},
		},
		{
			name:      "subagent",
			arguments: toolViewArguments{},
			want:      nil,
		},
		{
			name:      "mcp__github__create_issue",
			arguments: toolViewArguments{raw: []byte(`{"title":"bug","body":"x","labels":["a"]}`)},
			want:      []string{"body=x", "labels=[\"a\"]", "title=bug"},
		},
	}

	for _, testCase := range testCases {
		pairs := toolArgumentPairs(testCase.name, testCase.arguments)
		got := make([]string, 0, len(pairs))
		for _, pair := range pairs {
			got = append(got, pair.key+"="+pair.value)
		}
		if len(got) != len(testCase.want) {
			t.Fatalf(
				"toolArgumentPairs(%q) = %v, want %v",
				testCase.name,
				got,
				testCase.want,
			)
		}
		for index := range got {
			if got[index] != testCase.want[index] {
				t.Fatalf(
					"toolArgumentPairs(%q) = %v, want %v",
					testCase.name,
					got,
					testCase.want,
				)
			}
		}
	}
}

// TestOneLineCollapsesWhitespace 验证单行摘要会压掉换行和多余空白。
func TestOneLineCollapsesWhitespace(t *testing.T) {
	if got := oneLine("  a\n\tb   c  "); got != "a b c" {
		t.Fatalf("oneLine = %q, want %q", got, "a b c")
	}
}
