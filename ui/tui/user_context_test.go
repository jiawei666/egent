package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestUserBlockRendersRules 验证用户输入块上下各有一条细线，且不再使用箭头前缀。
func TestUserBlockRendersRules(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	rendered := ansi.Strip(current.renderUserBlock(&block{
		kind: blockUser,
		text: "first request",
	}, 40))
	lines := strings.Split(rendered, "\n")
	if len(lines) != 3 {
		t.Fatalf("user block lines = %d, want 3:\n%s", len(lines), rendered)
	}
	if !strings.HasPrefix(lines[0], "  ─") || !strings.HasPrefix(lines[2], "  ─") {
		t.Fatalf("user block rules = %q / %q, want thin rules", lines[0], lines[2])
	}
	if strings.Contains(rendered, "›") {
		t.Fatalf("user block = %q, want no arrow marker", rendered)
	}
	if !strings.Contains(lines[1], "first request") {
		t.Fatalf("user block = %q, want the message text", rendered)
	}
	if width := ansi.StringWidth(lines[0]); width != 40 {
		t.Fatalf("rule width = %d, want 40", width)
	}
}

// TestContextUsageRingAndColor 验证上下文占用按比例显示进度圈并分级着色。
func TestContextUsageRingAndColor(t *testing.T) {
	forceTrueColor(t)
	tests := []struct {
		// name 是子测试名称。
		name string
		// used 是已使用的 token 数。
		used int
		// ring 是期望的进度圈字符。
		ring string
		// high 表示期望使用错误色。
		high bool
		// medium 表示期望使用警告色。
		medium bool
	}{
		{name: "low", used: 32_000, ring: "◑"},
		{name: "medium", used: 60_000, ring: "◕", medium: true},
		{name: "high", used: 85_000, ring: "●", high: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			current := testModel(t)
			current.contextWindow = 100_000
			current.contextUsedTokens = test.used
			labels := current.contextUsageLabels()
			if len(labels) == 0 {
				t.Fatal("context usage labels are empty")
			}
			plain := ansi.Strip(labels[0])
			if !strings.Contains(plain, test.ring+" 上下文 ") {
				t.Fatalf("context usage = %q, want ring %q", plain, test.ring)
			}

			wantStyle := current.theme.success
			if test.high {
				wantStyle = current.theme.error
			} else if test.medium {
				wantStyle = current.theme.warning
			}
			style := lastSGRBefore(wantStyle.Render("x"), "x")
			if style == "" || !strings.Contains(labels[0], style) {
				t.Fatalf("context usage = %q, want style %q", labels[0], style)
			}
		})
	}
}

// TestContextUsagePendingUsesEmptyRing 验证首次模型调用前显示空进度圈。
func TestContextUsagePendingUsesEmptyRing(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.contextWindow = 100_000
	current.contextUsedTokens = 0

	labels := current.contextUsageLabels()
	if len(labels) != 1 {
		t.Fatalf("context usage labels = %#v, want one pending label", labels)
	}
	if plain := ansi.Strip(labels[0]); !strings.Contains(plain, "○ 上下文 --") {
		t.Fatalf("pending context usage = %q, want empty ring", plain)
	}
}
