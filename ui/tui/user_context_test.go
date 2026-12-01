package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestUserBlockUsesReverseSurface 验证用户输入块用反色底色块渲染，不再有
// 箭头和上下横线，每行补齐到整块宽度。
func TestUserBlockUsesReverseSurface(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	rendered := current.renderUserBlock(&block{
		kind: blockUser,
		text: "first request",
	}, 40)
	plain := ansi.Strip(rendered)
	lines := strings.Split(plain, "\n")
	if len(lines) != 1 {
		t.Fatalf("user block lines = %d, want one row:\n%s", len(lines), plain)
	}
	if !strings.Contains(lines[0], "first request") {
		t.Fatalf("user block = %q, want the message text", lines[0])
	}
	if width := ansi.StringWidth(lines[0]); width != 40 {
		t.Fatalf("user block width = %d, want full block width 40", width)
	}
	if strings.Contains(plain, "─") || strings.Contains(plain, "❯") {
		t.Fatalf("user block = %q, want no rule or arrow", plain)
	}
	reverse := lastSGRBefore(rendered, "first request")
	if want := lastSGRBefore(current.theme.userBlock.Render("x"), "x"); reverse != want {
		t.Fatalf("user block style = %q, want reverse surface %q", reverse, want)
	}
}

// TestUserBlockWrapsAndFillsEveryLine 验证多行输入每行都铺满反色底色。
func TestUserBlockWrapsAndFillsEveryLine(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	rendered := current.renderUserBlock(&block{
		kind: blockUser,
		text: "first line\nsecond line",
	}, 40)
	lines := strings.Split(ansi.Strip(rendered), "\n")
	if len(lines) != 2 {
		t.Fatalf("user block lines = %d, want two body rows:\n%s", len(lines), rendered)
	}
	for index, line := range lines {
		if width := ansi.StringWidth(line); width != 40 {
			t.Fatalf("row %d width = %d, want full block width", index, width)
		}
	}
	if !strings.Contains(lines[0], "first line") ||
		!strings.Contains(lines[1], "second line") {
		t.Fatalf("user block rows = %q, want both lines", lines)
	}
}

// TestContextUsageProgressBarAndColor 验证上下文占用按比例填充进度条并分级着色。
func TestContextUsageProgressBarAndColor(t *testing.T) {
	forceTrueColor(t)
	tests := []struct {
		// name 是子测试名称。
		name string
		// used 是已使用的 token 数。
		used int
		// filled 是期望点亮的进度条格数。
		filled int
		// percent 是期望展示的百分比。
		percent int
		// high 表示期望使用错误色。
		high bool
		// medium 表示期望使用警告色。
		medium bool
	}{
		{name: "low", used: 32_000, filled: 3, percent: 32},
		{name: "medium", used: 60_000, filled: 6, percent: 60, medium: true},
		{name: "high", used: 85_000, filled: 9, percent: 85, high: true},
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
			bar := strings.Repeat(contextBarFilled, test.filled) +
				strings.Repeat(contextBarEmpty, contextBarCells-test.filled)
			want := fmt.Sprintf("CTX %s %d%%", bar, test.percent)
			if !strings.HasPrefix(plain, want) {
				t.Fatalf("context usage = %q, want prefix %q", plain, want)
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

// TestContextUsagePendingUsesEmptyBar 验证首次模型调用前显示空进度条。
func TestContextUsagePendingUsesEmptyBar(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	current.contextWindow = 100_000
	current.contextUsedTokens = 0

	labels := current.contextUsageLabels()
	if len(labels) != 2 {
		t.Fatalf("context usage labels = %#v, want full and compact labels", labels)
	}
	emptyBar := strings.Repeat(contextBarEmpty, contextBarCells)
	if plain := ansi.Strip(labels[0]); plain != "CTX "+emptyBar+" --" {
		t.Fatalf("pending context usage = %q, want empty bar", plain)
	}
	if plain := ansi.Strip(labels[1]); plain != "CTX --" {
		t.Fatalf("compact pending context usage = %q, want plain text", plain)
	}
}

// TestUserBlockDropsArrowOnNarrowTerminal 验证极窄终端放不下箭头时退回纯缩进，
// 不会让正文超出终端宽度。
func TestUserBlockDropsArrowOnNarrowTerminal(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	rendered := ansi.Strip(current.renderUserBlock(&block{
		kind: blockUser,
		text: "hi",
	}, 4))
	for _, line := range strings.Split(rendered, "\n") {
		if width := ansi.StringWidth(line); width > 4 {
			t.Fatalf("user block line width = %d, want <= 4: %q", width, line)
		}
		if strings.Contains(line, userArrow) {
			t.Fatalf("user block line = %q, want no arrow at narrow width", line)
		}
	}
}
