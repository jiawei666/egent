package tui

import (
	"bytes"
	"os"
	"runtime"
)

// homeEndInputSequences 保存部分终端发送、但 Bubble Tea 尚未识别的
// Home/End 序列及其等价写法。
var homeEndInputSequences = []struct {
	from string
	to   string
}{
	{from: "\x1bOH", to: "\x1b[H"},
	{from: "\x1bOF", to: "\x1b[F"},
	{from: "\x1b[1;1H", to: "\x1b[H"},
	{from: "\x1b[1;1F", to: "\x1b[F"},
}

// normalizedTerminalInput 把常见 Home/End 变体转换成 Bubble Tea 认识的序列。
type normalizedTerminalInput struct {
	// File 提供终端文件描述符和底层读取。
	*os.File
	// pending 是已经转换、等待返回给读取方的数据。
	pending []byte
	// partial 是暂时无法判断是否属于 Home/End 序列的尾部。
	partial []byte
	// readErr 是底层读取返回、等待 pending 清空后继续传播的错误。
	readErr error
}

// newTerminalInput 在交互终端中创建带按键序列归一化的输入源。
func newTerminalInput() *normalizedTerminalInput {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	return &normalizedTerminalInput{File: os.Stdin}
}

// Read 读取终端输入并补齐 Bubble Tea 未覆盖的 Home/End 序列。
func (r *normalizedTerminalInput) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(r.pending) == 0 {
		if r.readErr != nil {
			err := r.readErr
			r.readErr = nil
			return 0, err
		}

		raw := make([]byte, 256)
		count, err := r.File.Read(raw)
		if count == 0 {
			if err != nil {
				return 0, err
			}
			continue
		}

		data := make([]byte, 0, len(r.partial)+count)
		data = append(data, r.partial...)
		data = append(data, raw[:count]...)
		r.partial = nil
		r.pending, r.partial = normalizeHomeEndSequences(data)
		r.readErr = err
	}

	count := copy(p, r.pending)
	r.pending = r.pending[count:]
	return count, nil
}

// normalizeHomeEndSequences 返回转换后的数据和需要等待后续字节的尾部。
func normalizeHomeEndSequences(data []byte) ([]byte, []byte) {
	output := append([]byte(nil), data...)
	for _, sequence := range homeEndInputSequences {
		output = bytes.ReplaceAll(
			output,
			[]byte(sequence.from),
			[]byte(sequence.to),
		)
	}
	// SS3 Home/End 可能被拆成两次读取；只暂存这个明确的短前缀。
	if bytes.HasSuffix(output, []byte("\x1bO")) {
		split := len(output) - 2
		return output[:split], output[split:]
	}
	return output, nil
}
