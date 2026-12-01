package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestZZProbeTable(t *testing.T) {
	source := strings.Join([]string{
		"| 方案 | 何时转成正常样式 | 代价 |",
		"| --- | --- | --- |",
		"| A. 只等 ack | 收到 `actionDoneMessage` 成功 | 改动小，但 ack 是毫秒级，\"待插入\"样式基本一闪而过，等于没效果 |",
		"| B. 等真正消费 | 收到当前轮次的下一个 `step_started` | 纯 TUI 改动，最长要等一个工具批次 |",
	}, "\n")
	for _, width := range []int{110, 72, 56} {
		out := ansi.Strip(newMarkdownRenderer(width, newTheme()).render(source))
		fmt.Printf("===== width %d =====\n%s\n", width, out)
		for _, line := range strings.Split(out, "\n") {
			positions := []int{}
			for i, r := range []rune(line) {
				if r == '│' {
					positions = append(positions, i)
				}
			}
			if len(positions) > 0 {
				fmt.Printf("cols=%v width=%d | %s\n", positions, ansi.StringWidth(line), line)
			}
		}
	}
}
