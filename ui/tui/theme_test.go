package tui

import (
	"strings"
	"testing"
)

// TestTrimStyledRightPreservesANSISuffix 验证清理行尾空白时保留 CSI 和 OSC 序列。
func TestTrimStyledRightPreservesANSISuffix(t *testing.T) {
	tests := []struct {
		// name 是测试场景名称。
		name string
		// input 是待处理文本。
		input string
		// want 是期望结果。
		want string
	}{
		{
			name:  "plain spaces",
			input: "line   ",
			want:  "line",
		},
		{
			name:  "space before CSI reset",
			input: "\x1b[31mtext   \x1b[0m",
			want:  "\x1b[31mtext\x1b[0m",
		},
		{
			name:  "multiple CSI sequences",
			input: "\x1b[31mtext   \x1b[0m\x1b[?25h  ",
			want:  "\x1b[31mtext\x1b[0m\x1b[?25h",
		},
		{
			name:  "OSC ending BEL",
			input: "\x1b]8;;https://example.com\x07label   \x1b]8;;\x07   ",
			want:  "\x1b]8;;https://example.com\x07label\x1b]8;;\x07",
		},
		{
			name:  "OSC ending ST",
			input: "\x1b]8;;https://example.com\x1b\\label   \x1b]8;;\x1b\\   ",
			want:  "\x1b]8;;https://example.com\x1b\\label\x1b]8;;\x1b\\",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := trimStyledRight(test.input); got != test.want {
				t.Fatalf("trimStyledRight() = %q, want %q", got, test.want)
			}
		})
	}
}

// TestTrimStyledRightHandlesLongStyledLine 验证长 ANSI 行按线性路径清理。
func TestTrimStyledRightHandlesLongStyledLine(t *testing.T) {
	body := "\x1b[38;5;250m" +
		strings.Repeat("history line ", 1999) +
		"history line"
	input := body + "   \x1b[0m\x1b[?25h  "
	want := body + "\x1b[0m\x1b[?25h"

	if got := trimStyledRight(input); got != want {
		t.Fatal("trimStyledRight() corrupted a long styled line")
	}
}
