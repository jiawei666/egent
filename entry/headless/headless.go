// Package headless 提供不启动终端界面的单轮运行入口。
//
// 它复用 app 包的装配，只把界面换成标准输出：助手正文写 Stdout，工具调用
// 与推理摘要写 Stderr。这里没有 main 函数，由 main 包的 -p/--print 一次性命令
// 和同目录测试用例启动。
package headless

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jiawei666/egent/app"
	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/core/runtime"
	"github.com/jiawei666/egent/domain"
)

const (
	// DefaultVersion 是未注入构建版本时用于 MCP 握手的版本号。
	DefaultVersion = "dev"
	// maxTitleRunes 是自动生成会话标题时保留的最大字符数。
	maxTitleRunes = 40
)

// headlessEnvVars 是测试入口用来描述本次无头运行的开关变量。
//
// 这些变量只应在启动无头运行前读取一次：Run 开始后立即清除，否则它们会被
// 工具派生的子进程继承。在仓库内执行 `go test ./...` 时，测试入口会读到
// 同一个 EGENT_HEADLESS_PROMPT，又启动一整套嵌套的无头运行。
var headlessEnvVars = []string{
	"EGENT_HEADLESS_PROMPT",
	"EGENT_HEADLESS_TITLE",
	"EGENT_HEADLESS_SESSION",
	"EGENT_HEADLESS_VERBOSE",
}

// scrubHeadlessEnv 清除无头运行的开关变量，避免被工具子进程重复触发。
func scrubHeadlessEnv() {
	for _, name := range headlessEnvVars {
		_ = os.Unsetenv(name)
	}
}

// Options 描述一次无头运行。
type Options struct {
	// Prompt 是本次轮次要执行的用户输入，必填。
	Prompt string
	// Title 是新建会话的标题，为空时由提示词首行派生。
	Title string
	// SessionID 是要继续的既有会话；为空表示新建会话。
	SessionID string
	// Verbose 表示把工具调用和推理摘要写到 Stderr。
	Verbose bool
	// Stdout 接收助手正文；为空时使用标准输出。
	Stdout io.Writer
	// Stderr 接收过程信息和错误；为空时使用标准错误。
	Stderr io.Writer
	// Version 是构建版本，为空时使用 DefaultVersion。
	Version string
}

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
}

// handle 处理一条会话订阅事件。
func (p *printer) handle(event runtime.SessionEvent) {
	if delta := event.Event.Delta; delta != nil {
		if delta.Text != "" {
			_, _ = io.WriteString(p.stdout, delta.Text)
			p.wroteText = true
			p.lastByte = delta.Text[len(delta.Text)-1]
		}
		if p.verbose && delta.ReasoningSummary != "" {
			p.writeStderr(delta.ReasoningSummary)
		}
		return
	}
	if !p.verbose {
		return
	}
	switch event.Event.Type {
	case domain.EventToolStarted:
		if event.Event.ToolCall != nil {
			p.writeStderr(fmt.Sprintf("[tool] %s\n", event.Event.ToolCall.Name))
		}
	case domain.EventToolCompleted:
		if event.Event.ToolCall != nil {
			status := "ok"
			if event.Event.ToolResult != nil && event.Event.ToolResult.IsError {
				status = "error"
			}
			p.writeStderr(fmt.Sprintf("[tool] %s %s\n", event.Event.ToolCall.Name, status))
		}
	case domain.EventContextCompacted:
		p.writeStderr("[context] compacted\n")
	}
}

// writeStderr 写过程信息，并记录最后一个字节以便补换行。
func (p *printer) writeStderr(text string) {
	if text == "" {
		return
	}
	_, _ = io.WriteString(p.stderr, text)
	p.lastStderrByte = text[len(text)-1]
}

// finish 在正文没有以换行结尾时补一个换行，避免 shell 提示符紧跟正文。
func (p *printer) finish() {
	if p.wroteText && p.lastByte != '\n' {
		fmt.Fprintln(p.stdout)
	}
}

// finishStderr 让标准错误以换行结尾，保证终态摘要独占一行。
//
// 推理摘要是不带换行的增量，直接打印摘要会把它和终态行粘在一起，
// 按行解析终态的地方就取不到会话标识。重复调用只补一个换行。
func (p *printer) finishStderr() {
	if p.lastStderrByte != 0 && p.lastStderrByte != '\n' {
		fmt.Fprintln(p.stderr)
		p.lastStderrByte = '\n'
	}
}

// Run 装配依赖并执行一次轮次。
//
// 与 TUI 共用 app 包的装配，启动轮次前等待后台 MCP 加载完成。
func Run(ctx context.Context, options Options) error {
	if strings.TrimSpace(options.Prompt) == "" {
		return fmt.Errorf("headless: prompt is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	stdout, stderr := options.Stdout, options.Stderr
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	version := options.Version
	if version == "" {
		version = DefaultVersion
	}
	// 参数已经从 Options 取到，后续不再需要这些环境变量；先清掉再装配，
	// 保证 bash 工具派生的子进程不会重新进入无头入口。
	scrubHeadlessEnv()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	application, err := app.New(ctx, cfg, app.Options{Version: version})
	if err != nil {
		return err
	}
	var manager *runtime.Manager
	defer func() {
		// 先让 Runtime 收尾再关连库：取消残留的轮次并释放会话占用，
		// 否则无头进程退出后占用会留到心跳过期。
		if manager != nil {
			if err := manager.Shutdown(context.WithoutCancel(ctx)); err != nil {
				slog.Warn("headless runtime shutdown failed", "error", err)
			}
		}
		if closeErr := application.Close(); closeErr != nil {
			slog.Error("headless shutdown failed", "error", closeErr)
		}
	}()

	manager, err = application.Manager(ctx)
	if err != nil {
		return err
	}
	if err := application.WaitMCP(ctx); err != nil {
		return err
	}

	messages := []domain.Message{{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: options.Prompt},
		},
		Source: domain.MessageSource{
			Kind: domain.MessageSourceUser,
		},
		CreatedAt: time.Now(),
	}}
	// `/技能名` 的正文注入与 TUI 走同一条路径。
	messages = append(
		messages,
		application.Skills().MentionedSkillMessages(options.Prompt)...,
	)

	session, err := openSession(
		ctx,
		manager,
		options,
		application.WorkingDirectory(),
		application.SystemPrompt(),
	)
	if err != nil {
		return err
	}

	out := &printer{stdout: stdout, stderr: stderr, verbose: options.Verbose}
	slog.Info(
		"headless run starting",
		"session_id", session.ID,
		"session_title", session.Title,
		"workdir", application.WorkingDirectory(),
	)
	outcome, runErr := runTurn(
		ctx,
		manager,
		session,
		domain.TurnInput{Messages: messages},
		out,
	)

	// 没有流式增量时退回到终态结果，保证正文一定输出。
	if !out.wroteText && outcome.Result != nil {
		fmt.Fprint(stdout, messageText(outcome.Result.Message))
		out.wroteText = true
	}
	out.finish()
	out.finishStderr()

	// 终态摘要按固定格式写到标准错误，失败时也输出，调用方据此取回会话标识。
	if outcome.Info.SessionID != "" {
		fmt.Fprintf(
			stderr,
			"session %s turn %d %s\n",
			outcome.Info.SessionID,
			outcome.Info.TurnSequence,
			outcome.Status,
		)
	}

	if errors.Is(runErr, context.Canceled) {
		slog.Info("headless run canceled", "session_id", session.ID)
		return nil
	}
	return runErr
}

// openSession 返回本次运行使用的会话。
//
// SessionID 为空时新建会话；否则读取持久化记录确认会话存在，Agent 类型和工具
// 快照都由 Runtime 从记录恢复。
func openSession(
	ctx context.Context,
	manager *runtime.Manager,
	options Options,
	workingDirectory string,
	systemPrompt string,
) (domain.Session, error) {
	if sessionID := strings.TrimSpace(options.SessionID); sessionID != "" {
		snapshot, err := manager.LoadSession(ctx, sessionID)
		if err != nil {
			return domain.Session{}, fmt.Errorf("load session %s: %w", sessionID, err)
		}
		if snapshot.Session.AgentType == "" {
			return domain.Session{}, fmt.Errorf(
				"session %s has no agent type; start a new session instead",
				sessionID,
			)
		}
		return snapshot.Session, nil
	}
	title := options.Title
	if strings.TrimSpace(title) == "" {
		title = sessionTitle(options.Prompt)
	}
	return manager.CreateSession(ctx, runtime.CreateSessionRequest{
		Title:              title,
		WorkingDir:         workingDirectory,
		AgentType:          domain.AgentTypeMain,
		InitialInstruction: systemPrompt,
	})
}

// runTurn 订阅会话事件、启动一轮，并按顺序把事件交给 printer。
//
// 订阅必须先于 StartTurn 建立，否则这一轮的增量就收不到；上下文取消时取消
// 运行中的轮次再返回终态。
func runTurn(
	ctx context.Context,
	manager *runtime.Manager,
	session domain.Session,
	input domain.TurnInput,
	out *printer,
) (runtime.TurnOutcome, error) {
	subscription, err := manager.SubscribeSession(ctx, session.ID)
	if err != nil {
		return runtime.TurnOutcome{}, fmt.Errorf("subscribe session: %w", err)
	}
	defer subscription.Close()

	handle, err := manager.StartTurn(ctx, runtime.StartTurnRequest{
		SessionID: session.ID,
		Input:     input,
	})
	if err != nil {
		return runtime.TurnOutcome{}, fmt.Errorf("start turn: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			// 取消后轮次仍会结算一次，用独立上下文收尾。
			_ = manager.CancelTurn(context.Background(), handle.Info().TurnID)
			return settleTurn(ctx, handle)
		case event, ok := <-subscription.Events():
			if !ok {
				// 订阅提前结束（取消或积压超限）不影响轮次结算，
				// 继续等待终态，并把事件流失原因一并返回。
				outcome, waitErr := settleTurn(ctx, handle)
				if subscriptionErr := subscription.Err(); subscriptionErr != nil {
					return outcome, errors.Join(waitErr, subscriptionErr)
				}
				return outcome, waitErr
			}
			out.handle(event)
			if isTerminalEvent(event.Event.Type) {
				return settleTurn(ctx, handle)
			}
		}
	}
}

// settleTurn 等待轮次结算，并保证取消原因不会丢掉终态信息。
//
// 用独立上下文等待：终态事件出现时轮次已经开始结算，此时若传入已取消的上下文，
// Wait 会立刻返回空终态，把轮次状态和结果一起丢掉。
func settleTurn(
	ctx context.Context,
	handle *runtime.TurnHandle,
) (runtime.TurnOutcome, error) {
	outcome, waitErr := handle.Wait(context.Background())
	if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(waitErr, ctxErr) {
		waitErr = errors.Join(waitErr, ctxErr)
	}
	return outcome, waitErr
}

// isTerminalEvent 报告事件类型是否代表轮次已经进入终态。
func isTerminalEvent(eventType domain.TurnEventType) bool {
	switch eventType {
	case domain.EventTurnCompleted, domain.EventTurnFailed:
		return true
	default:
		return false
	}
}

// sessionTitle 用提示词首行生成会话标题，超长时截断。
func sessionTitle(prompt string) string {
	firstLine := strings.TrimSpace(strings.SplitN(strings.TrimSpace(prompt), "\n", 2)[0])
	runes := []rune(firstLine)
	if len(runes) <= maxTitleRunes {
		return firstLine
	}
	return string(runes[:maxTitleRunes]) + "…"
}

// messageText 拼接消息中的文本分段。
func messageText(message domain.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		if value, ok := part.(domain.TextPart); ok {
			text.WriteString(value.Text)
		}
	}
	return text.String()
}
