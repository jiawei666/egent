package tui

import (
	"bytes"
	"os"
	"runtime"
)

// keyInputSequences 保存部分终端发送、但 Bubble Tea 尚未识别的按键序列。
var keyInputSequences = []struct {
	from string
	to   string
}{
	{from: "\x1bOH", to: "\x1b[H"},
	{from: "\x1bOF", to: "\x1b[F"},
	{from: "\x1b[1;1H", to: "\x1b[H"},
	{from: "\x1b[1;1F", to: "\x1b[F"},
}

// newlineInputSequences 保存各种「插入换行」的按键序列。
//
// Enter 只负责提交，换行来自 Shift+Enter 或 Alt+Enter。Bubble Tea v1 既不认
// CSI-u 与 modifyOtherKeys 里的 Shift+Enter，也不认 ESC+CR 形式的 Alt+Enter：
// 后者会被拆成 esc 和 enter 两个事件，等于先取消轮次再提交草稿。这里统一
// 改写成一段只含换行的括号粘贴，输入框按「粘贴一段文本」插入换行。
var newlineInputSequences = []string{
	"\x1b\r",        // Alt+Enter
	"\x1b\n",        // Alt+Enter（少数终端发 LF）
	"\x1b[13;2u",    // Shift+Enter（Kitty 键盘协议）
	"\x1b[27;2;13~", // Shift+Enter（xterm modifyOtherKeys）
}

const (
	// pastedNewlineSequence 是换行按键改写成的「粘贴一个换行」序列。
	pastedNewlineSequence = "\x1b[200~\n\x1b[201~"
	// bracketedPasteStart 是终端括住粘贴内容时写入的起始序列。
	bracketedPasteStart = "\x1b[200~"
	// bracketedPasteEnd 是终端括住粘贴内容时写入的结束序列。
	bracketedPasteEnd = "\x1b[201~"
)

// normalizedTerminalInput 把终端输入归一化成 Bubble Tea 认识的序列。
//
// file 故意嵌在字段里而不是直接嵌入 *os.File，也不能暴露 Name()：Bubble Tea
// 用 cancelreader 包住输入源，一旦输入源满足 cancelreader.File（ReadWriteCloser
// + Fd + Name），cancelreader 会先用 kqueue 等文件描述符可读再调 Read。这里把
// 从描述符读到的一大块归一化后按 256 字节分批交出，留在缓冲区的尾部不在描述符
// 上了，等它交付就永远等不到：一段粘贴的最后几 KB 连同粘贴结束序列一起卡住，
// 直到随便再按一个键把描述符变成可读，才会一下子全部出现。缺少 Name() 时
// cancelreader 退回 fallbackCancelReader，每次直接调 Read，缓冲区里的数据当场
// 交得出去。
type normalizedTerminalInput struct {
	// file 提供终端文件描述符和底层读取。
	file *os.File
	// pending 是已经转换、等待返回给读取方的数据。
	pending []byte
	// partial 是暂时无法判断是否属于已知序列的尾部。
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
	return &normalizedTerminalInput{file: os.Stdin}
}

// Read 读取终端输入并归一化按键序列。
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

		raw := make([]byte, 4096)
		count, err := r.file.Read(raw)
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
		r.pending, r.partial = normalizeTerminalInput(data)
		r.readErr = err
	}

	count := copy(p, r.pending)
	r.pending = r.pending[count:]
	return count, nil
}

// Write 委托给底层终端，Bubble Tea 靠 ReadWriteCloser 判断输入源是不是终端。
func (r *normalizedTerminalInput) Write(p []byte) (int, error) {
	return r.file.Write(p)
}

// Close 委托给底层终端。
func (r *normalizedTerminalInput) Close() error {
	return r.file.Close()
}

// Fd 返回底层终端的文件描述符，Bubble Tea 用它给终端进入原始模式。
func (r *normalizedTerminalInput) Fd() uintptr {
	return r.file.Fd()
}

// normalizeTerminalInput 返回归一化后的数据和需要等待后续字节的尾部。
func normalizeTerminalInput(data []byte) ([]byte, []byte) {
	output := append([]byte(nil), data...)
	for _, sequence := range keyInputSequences {
		output = bytes.ReplaceAll(
			output,
			[]byte(sequence.from),
			[]byte(sequence.to),
		)
	}
	for _, sequence := range newlineInputSequences {
		output = bytes.ReplaceAll(
			output,
			[]byte(sequence),
			[]byte(pastedNewlineSequence),
		)
	}
	// 序列可能被拆成两次读取；只暂存明确的短前缀，别把单独的 Esc 也扣下。
	if prefix := trailingSequencePrefix(output); prefix > 0 {
		split := len(output) - prefix
		return output[:split], output[split:]
	}
	return output, nil
}

// trailingSequencePrefix 返回末尾可能是某个已知序列前缀的字节数。
//
// 只暂存至少两个字节的片段：单独的 Esc 是「取消」按键，不能压着不发。
func trailingSequencePrefix(data []byte) int {
	longest := 0
	check := func(sequence string) {
		for size := 2; size < len(sequence) && size <= len(data); size++ {
			if !bytes.HasSuffix(data, []byte(sequence[:size])) {
				continue
			}
			longest = max(longest, size)
		}
	}
	for _, sequence := range newlineInputSequences {
		check(sequence)
	}
	for _, sequence := range keyInputSequences {
		check(sequence.from)
	}
	return longest
}
