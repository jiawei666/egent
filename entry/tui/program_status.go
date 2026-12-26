package tui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

const (
	// programStatusApp 是上报给终端的程序标识。
	programStatusApp = "egent"
)

// 终端进度条序列（OSC 9;4）。
//
// 进度条由终端自己绘制，程序只能上报「在跑」和「停了」：百分比由终端
// 决定怎么展示，不确定进度时用不定态。
const (
	// progressBarIndeterminate 表示正在运行但没有百分比。
	progressBarIndeterminate = "\x1b]9;4;3\x07"
	// progressBarClear 表示收起进度条。
	progressBarClear = "\x1b]9;4;0\x07"
)

// programState 是 Program Status Protocol 的程序状态。
type programState string

const (
	// programStateIdle 表示空闲，等待用户下一条指令。
	programStateIdle programState = "idle"
	// programStateWorking 表示正在运行。
	programStateWorking programState = "working"
	// programStateDone 表示完成，结果等待用户查看。
	programStateDone programState = "done"
	// programStateError 表示失败并停止。
	programStateError programState = "error"
)

// serializedWriter 让渲染器输出和程序状态上报共用同一把锁。
//
// 程序状态序列不是屏幕内容，必须整条写进去，不能插在一帧画面中间，
// 否则终端会把它当成画面的一部分。
//
// 它同时把底层文件描述符透传出去：Bubble Tea 靠 Fd() 判断输出是不是
// 终端，拿不到就永远不发 WindowSizeMsg，界面会一直停在启动文案。
type serializedWriter struct {
	// mu 保护 out 的写入顺序。
	mu sync.Mutex
	// out 是真正的终端输出。
	out io.Writer
	// file 是底层终端文件，为空表示输出不是终端。
	file *os.File
}

// Write 在锁内写入终端输出。
func (w *serializedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(data)
}

// Fd 返回底层终端的文件描述符，让调用方能探测终端尺寸。
func (w *serializedWriter) Fd() uintptr {
	if w.file == nil {
		return ^uintptr(0)
	}
	return w.file.Fd()
}

// Read 委托给底层终端，满足 Bubble Tea 对输出文件的接口要求。
func (w *serializedWriter) Read(data []byte) (int, error) {
	if w.file == nil {
		return 0, io.EOF
	}
	return w.file.Read(data)
}

// Close 委托给底层终端；Bubble Tea 只在启用压缩时才关闭输出。
func (w *serializedWriter) Close() error {
	if w.file == nil {
		return nil
	}
	return w.file.Close()
}

// writeSequence 在锁内写入一条完整的终端控制序列。
func (w *serializedWriter) writeSequence(sequence string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = io.WriteString(w.out, sequence)
}

// programStatusReporter 通过 OSC 7501 向终端上报运行状态。
//
// 支持该协议的终端（例如 Rex）会在标签页上显示「空闲」「working」等状态；
// 不支持的终端会忽略这条序列，因此不需要先做能力探测。状态不变时不重复
// 上报，避免每次重绘都往终端写一遍。
type programStatusReporter struct {
	// writer 是与渲染器共用的串行化输出。
	writer *serializedWriter
	// mu 保护 last 的读写。
	mu sync.Mutex
	// last 是最近一次上报的状态，空表示还没上报过。
	last programState
	// progressBar 表示终端支持并启用了进度条上报。
	progressBar bool
	// progressBarBusy 是最近一次上报的进度条状态。
	progressBarBusy bool
	// progressBarSent 表示已经写过一次进度条序列。
	//
	// 首次上报即使是「空闲」也必须写：终端标签页可能残留上一个进程留下的
	// 进度条，只有主动发清除序列才能收掉。
	progressBarSent bool
}

// newProgramStatusReporter 创建状态上报器，writer 为空时返回 nil。
func newProgramStatusReporter(writer *serializedWriter) *programStatusReporter {
	if writer == nil {
		return nil
	}
	return &programStatusReporter{
		writer:      writer,
		progressBar: supportsProgressBar(os.Environ()),
	}
}

// progressBarTerminals 是支持 OSC 9;4 进度条的终端标识。
//
// iTerm2、Ghostty、Rio 和 Windows Terminal 支持；其他终端收到这条序列
// 大多会忽略，但先做判断可以少写一些无用输出。
var progressBarTerminals = []string{"iterm", "ghostty", "rio"}

// supportsProgressBar 判断当前终端是否支持 OSC 9;4 进度条。
//
// TERM_PROGRAM 覆盖 iTerm.app 和 ghostty，LC_TERMINAL 覆盖 iTerm2，
// WT_SESSION 是 Windows Terminal 的标记。
func supportsProgressBar(environment []string) bool {
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if !found || value == "" {
			continue
		}
		switch key {
		case "WT_SESSION":
			return true
		case "TERM_PROGRAM", "LC_TERMINAL":
			lowered := strings.ToLower(value)
			for _, terminal := range progressBarTerminals {
				if strings.Contains(lowered, terminal) {
					return true
				}
			}
		}
	}
	return false
}

// reportProgressBar 上报进度条状态，与上次相同时直接跳过。
func (r *programStatusReporter) reportProgressBar(busy bool) {
	if r == nil || r.writer == nil || !r.progressBar {
		return
	}
	r.mu.Lock()
	if r.progressBarSent && r.progressBarBusy == busy {
		r.mu.Unlock()
		return
	}
	r.progressBarBusy = busy
	r.progressBarSent = true
	r.mu.Unlock()

	sequence := progressBarClear
	if busy {
		sequence = progressBarIndeterminate
	}
	r.writer.writeSequence(sequence)
}

// report 上报一个状态，与上次相同时直接跳过。
func (r *programStatusReporter) report(state programState) {
	if r == nil || r.writer == nil {
		return
	}
	r.mu.Lock()
	if r.last == state {
		r.mu.Unlock()
		return
	}
	r.last = state
	r.mu.Unlock()

	// 每个上报都要重复 app：协议规定一次上报会整体替换终端保存的记录。
	r.writer.writeSequence(fmt.Sprintf(
		"\x1b]7501;state=%s:app=%s\x1b\\",
		state,
		programStatusApp,
	))
}
