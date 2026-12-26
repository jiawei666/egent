package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/jiawei666/egent/entry/client"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// printer 把轮次事件转成命令行输出。
type printer struct {
	// stdout 接收助手正文。
	stdout io.Writer
	// stderr 接收工具与推理等过程信息。
	stderr io.Writer
	// verbose 表示是否输出过程信息。
	verbose bool
	// wroteText 表示已经输出过正文增量。
	wroteText bool
	// lastByte 是已经输出正文的最后一个字节，用于判断是否需要补换行。
	lastByte byte
	// lastStderrByte 是已经写到标准错误的最后一个字节，同样用于补换行。
	lastStderrByte byte
	// toolNames 按调用标识关联工具开始和完成事件，完成事件只携带结果。
	toolNames map[string]string
}

// consume 消费到本轮终态或断流，仅在通道关闭后读取订阅错误。
func (p *printer) consume(ctx context.Context, stream client.EventStream, turnID string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event, ok := <-stream.Events():
			if !ok {
				return stream.Err()
			}
			if event.GetTurnId() != turnID {
				continue
			}
			if p.handle(event) {
				return nil
			}
		}
	}
}

// handle 处理一条本轮事件，报告轮次是否已经到达终态。
func (p *printer) handle(event *egentv2.SessionEvent) bool {
	if delta := event.GetModelDelta(); delta != nil {
		p.writeText(delta.GetText())
		if p.verbose && delta.GetReasoningSummary() != "" {
			p.writeStderr(delta.GetReasoningSummary())
		}
		return false
	}
	if finished := event.GetTurnFinished(); finished != nil {
		if p.verbose {
			p.writeStderr(fmt.Sprintf("[turn] %s\n", turnStatusText(finished.GetStatus())))
		}
		return true
	}
	if !p.verbose {
		return false
	}
	switch {
	case event.GetToolStarted() != nil:
		call := event.GetToolStarted()
		if p.toolNames == nil {
			p.toolNames = make(map[string]string)
		}
		p.toolNames[call.GetCallId()] = call.GetName()
		p.writeStderr(fmt.Sprintf("[tool] %s\n", call.GetName()))
	case event.GetToolCompleted() != nil:
		result := event.GetToolCompleted()
		name := p.toolNames[result.GetCallId()]
		delete(p.toolNames, result.GetCallId())
		status := "ok"
		if result.GetIsError() {
			status = "error"
		}
		p.writeStderr(fmt.Sprintf("[tool] %s %s\n", name, status))
	case event.GetContextCompacted() != nil:
		p.writeStderr("[context] compacted\n")
	}
	return false
}

// writeText 记录流式增量或最终消息的末字节，避免多补换行。
func (p *printer) writeText(text string) {
	if text != "" {
		_, _ = io.WriteString(p.stdout, text)
		p.wroteText = true
		p.lastByte = text[len(text)-1]
	}
}

// writeStderr 写过程信息，并记录最后一个字节以便补换行。
func (p *printer) writeStderr(text string) {
	_, _ = io.WriteString(p.stderr, text)
	p.lastStderrByte = text[len(text)-1]
}

// finish 补齐换行，保证终态摘要独占一行，脚本可据此取回会话标识。
func (p *printer) finish(turn *egentv2.Turn) {
	if p.wroteText && p.lastByte != '\n' {
		fmt.Fprintln(p.stdout)
	}
	if p.lastStderrByte != 0 && p.lastStderrByte != '\n' {
		fmt.Fprintln(p.stderr)
	}
	if turn.GetSessionId() != "" {
		fmt.Fprintf(p.stderr, "session %s turn %d %s\n", turn.GetSessionId(), turn.GetSequence(), turnStatusText(turn.GetStatus()))
	}
}

// turnStatusText 返回轮次状态的展示名，与协议枚举一一对应。
func turnStatusText(status egentv2.TurnStatus) string {
	switch status {
	case egentv2.TurnStatus_TURN_STATUS_ACCEPTED:
		return "accepted"
	case egentv2.TurnStatus_TURN_STATUS_RUNNING:
		return "running"
	case egentv2.TurnStatus_TURN_STATUS_COMPLETED:
		return "completed"
	case egentv2.TurnStatus_TURN_STATUS_FAILED:
		return "failed"
	case egentv2.TurnStatus_TURN_STATUS_CANCELED:
		return "canceled"
	case egentv2.TurnStatus_TURN_STATUS_INTERRUPTED:
		return "interrupted"
	default:
		return "unspecified"
	}
}
