package tui

import (
	"testing"
)

// TestNormalizeHomeEndSequences 验证常见 Home/End 终端序列会转换为
// Bubble Tea 已识别的 CSI 形式。
func TestNormalizeHomeEndSequences(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		output  string
		partial string
	}{
		{
			name:   "ss3 home",
			input:  "\x1bOH",
			output: "\x1b[H",
		},
		{
			name:   "ss3 end",
			input:  "\x1bOF",
			output: "\x1b[F",
		},
		{
			name:   "explicit xterm home",
			input:  "\x1b[1;1H",
			output: "\x1b[H",
		},
		{
			name:   "explicit xterm end",
			input:  "\x1b[1;1F",
			output: "\x1b[F",
		},
		{
			name:    "split ss3 prefix",
			input:   "\x1bO",
			partial: "\x1bO",
		},
		{
			name:   "mixed input",
			input:  "a\x1bOHb\x1bOFc",
			output: "a\x1b[Hb\x1b[Fc",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output, partial := normalizeHomeEndSequences([]byte(test.input))
			if string(output) != test.output {
				t.Fatalf("output = %q, want %q", output, test.output)
			}
			if string(partial) != test.partial {
				t.Fatalf("partial = %q, want %q", partial, test.partial)
			}
		})
	}
}
