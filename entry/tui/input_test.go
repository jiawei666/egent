package tui

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

// cancelReaderFileShape 对齐 cancelreader.File：读、写、关闭、文件描述符和名字。
//
// 名字是关键：Bubble Tea 用 cancelreader 包住输入源，同时满足这几项的输入源会
// 被 kqueue 先等描述符可读再调 Read，缓冲区里剩下的字节就再也交不出去。
type cancelReaderFileShape interface {
	io.ReadWriteCloser
	Fd() uintptr
	Name() string
}

// terminalFileShape 对齐 x/term.File：Bubble Tea 靠它给终端进入原始模式。
type terminalFileShape interface {
	io.ReadWriteCloser
	Fd() uintptr
}

// Test终端输入源不暴露文件描述符等待 锁住两条输入源契约：一是归一化输入源不能
// 长得像 cancelreader.File，否则留在一大块读取缓冲区里的尾部不会交付，一段粘贴
// 的最后几 KB 连同结束序列卡住，直到下一次按键把描述符变成可读才一起出现；
// 二是它仍要能给出文件描述符，否则终端进不了原始模式。
func Test终端输入源不暴露文件描述符等待(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	defer reader.Close()

	input := &normalizedTerminalInput{file: reader}
	if _, ok := any(input).(cancelReaderFileShape); ok {
		t.Error("归一化输入源暴露了 Name()，cancelreader 会按文件描述符就绪阻塞缓冲区数据")
	}
	if _, ok := any(input).(terminalFileShape); !ok {
		t.Error("归一化输入源缺少文件描述符接口，Bubble Tea 无法让终端进入原始模式")
	}

	payload := []byte(strings.Repeat(
		"这是一段粘贴进来的长文本 with english words。\n",
		200,
	))
	go func() {
		_, _ = writer.Write(payload)
		_ = writer.Close()
	}()

	// 读取方一次只要 256 字节：归一化输入源整块读进来，剩下的必须马上能取走，
	// 不能等描述符再出现新数据。
	got := make([]byte, 0, len(payload))
	buf := make([]byte, 256)
	for {
		count, readErr := input.Read(buf)
		got = append(got, buf[:count]...)
		if readErr != nil {
			if readErr != io.EOF {
				t.Fatalf("read input: %v", readErr)
			}
			break
		}
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("取回 %d 字节，期望 %d 字节，尾部被留在缓冲区里", len(got), len(payload))
	}
}
