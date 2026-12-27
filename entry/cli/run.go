package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/entry/client"
	"github.com/jiawei666/egent/pkg/skillmention"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// 启动轮次前等待工具就绪的参数。
//
// 内核在工具（含 MCP）加载完成前用 ErrRuntimeToolsLoading 拒绝 StartTurn。交互式
// 客户端可以在加载期间先把界面显示出来，由界面拦住提交；一次性命令没有第二次机会，
// 只能在提交前把加载等完，否则每次 `egent -p` 都会直接失败。
const (
	// toolsReadyPoll 是两次查询之间的轮询间隔。
	//
	// 每次查询只是一次本机 GetInfo，代价可以忽略；200ms 让就绪后最多再等一个间隔
	// 就启动轮次，脚本感知不到这段延迟。
	toolsReadyPoll = 200 * time.Millisecond
	// toolsReadyTimeout 是等待工具就绪的总时长。
	//
	// MCP 服务器并发加载，单个服务器的握手与工具发现受配置里的 startup_timeout
	// 限制（缺省 30 秒），再加上 npx 一类命令首次下载包和进程启动的耗时，60 秒覆盖
	// 常见情况；超过这个时间说明服务器配置本身有问题，此时报错比让脚本无限挂起更
	// 容易定位。
	toolsReadyTimeout = 60 * time.Second
)

// maxTitleRunes 是自动生成会话标题时保留的最大字符数。
const maxTitleRunes = 40

// toolsReadyLimits 描述等待工具就绪的轮询间隔与总时长。
//
// 生产路径用上面的常量；测试需要把等待压缩到毫秒级才能断言超时，因此把两个时长
// 作为参数往下传。
type toolsReadyLimits struct {
	// poll 是两次查询之间的间隔。
	poll time.Duration
	// timeout 是从开始等待到放弃的总时长。
	timeout time.Duration
}

// runOptions 描述一次无头运行。
type runOptions struct {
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
	// Version 是调用方传入的构建版本，MCP 握手由共享内核负责。
	Version string
}

// runHeadless 连接内核并执行一次轮次，退出时只断开本次连接。
func runHeadless(ctx context.Context, options runOptions) error {
	if strings.TrimSpace(options.Prompt) == "" {
		return fmt.Errorf("headless: prompt is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// 启动内核前清掉测试入口的开关，防止工具子进程递归启动无头测试。
	for _, name := range []string{"EGENT_HEADLESS_PROMPT", "EGENT_HEADLESS_TITLE", "EGENT_HEADLESS_SESSION", "EGENT_HEADLESS_VERBOSE"} {
		_ = os.Unsetenv(name)
	}
	// 默认日志会混入脚本解析的标准错误，进程日志由共享内核负责。
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	defer slog.SetDefault(previous)
	cfg, err := config.Load(options.Version)
	if err != nil {
		return err
	}
	workingDirectory, err := filepath.Abs(cfg.Tools.WorkingDirectory)
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	c, err := client.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer c.Disconnect()
	return run(ctx, c, options, workingDirectory)
}

// run 用生产参数执行一次轮次：先等工具就绪，再提交输入。
func run(ctx context.Context, c *client.Client, options runOptions, workingDirectory string) error {
	return runWithLimits(ctx, c, options, workingDirectory, toolsReadyLimits{
		poll:    toolsReadyPoll,
		timeout: toolsReadyTimeout,
	})
}

// runWithLimits 打开会话，提交用户输入与点名技能，并输出本轮结果。
func runWithLimits(ctx context.Context, c *client.Client, options runOptions, workingDirectory string, limits toolsReadyLimits) error {
	// 先等工具就绪再开会话：工具没等到时会话不会被创建，不会留下空壳会话。
	if err := waitToolsReady(ctx, c, limits); err != nil {
		return err
	}
	session, err := openSession(ctx, c, options, workingDirectory)
	if err != nil {
		return err
	}
	inputs, err := turnInputs(ctx, c, options.Prompt, session.GetWorkingDir())
	if err != nil {
		return err
	}

	out := &printer{stdout: options.Stdout, stderr: options.Stderr, verbose: options.Verbose}
	if out.stdout == nil {
		out.stdout = os.Stdout
	}
	if out.stderr == nil {
		out.stderr = os.Stderr
	}
	turn, final, turnErr := runTurn(ctx, c, &egentv2.StartTurnRequest{
		SessionId: session.GetId(), Inputs: inputs,
	}, out)
	if !out.wroteText && final != nil {
		for _, part := range final.GetParts() {
			if text := part.GetText(); text != "" {
				out.writeText(text)
			}
		}
	}
	out.finish(turn)
	if errors.Is(ctx.Err(), context.Canceled) {
		// cli 根据调用上下文将信号中断映射到退出码 130。
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch turn.GetStatus() {
	case egentv2.TurnStatus_TURN_STATUS_CANCELED:
		return context.Canceled
	case egentv2.TurnStatus_TURN_STATUS_COMPLETED:
		if !out.wroteText && turn.GetFinalMessageId() != "" && final == nil {
			return fmt.Errorf("headless: missing final message %s", turn.GetFinalMessageId())
		}
	case egentv2.TurnStatus_TURN_STATUS_FAILED, egentv2.TurnStatus_TURN_STATUS_INTERRUPTED:
		reason := turn.GetFailure().GetMessage()
		return errors.Join(turnErr, fmt.Errorf("turn %s %s: %s", turn.GetId(), turnStatusText(turn.GetStatus()), reason))
	default:
		if turnErr == nil {
			return fmt.Errorf("headless: unexpected turn status %q", turnStatusText(turn.GetStatus()))
		}
	}
	return turnErr
}

// turnInputs 组装本轮输入：用户正文后追加按 /技能名 点名的技能引用。
//
// 技能正文由内核按会话工作目录展开，客户端只提交名称。
func turnInputs(ctx context.Context, c *client.Client, prompt string, workingDirectory string) ([]*egentv2.UserInput, error) {
	inputs := []*egentv2.UserInput{{Parts: []*egentv2.InputPart{{
		Value: &egentv2.InputPart_Text{Text: prompt},
	}}}}
	catalog, err := c.ListSkills(ctx, workingDirectory)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	known := make(map[string]bool, len(catalog))
	for _, skill := range catalog {
		known[skill.GetName()] = true
	}
	for _, name := range skillmention.Names(prompt, func(name string) bool { return known[name] }) {
		inputs = append(inputs, &egentv2.UserInput{Parts: []*egentv2.InputPart{{
			Value: &egentv2.InputPart_SkillName{SkillName: name},
		}}})
	}
	return inputs, nil
}

// waitToolsReady 轮询内核的工具加载状态，直到就绪、取消或超时。
//
// 这里只用 GetInfo 的 MCPLoading 做判断，不绕过内核自己的就绪检查：真正是否接受
// 轮次仍由 StartTurn 决定，所以加载状态发生变化时最多多撞一次拒绝。
func waitToolsReady(ctx context.Context, c *client.Client, limits toolsReadyLimits) error {
	deadline := time.Now().Add(limits.timeout)
	for {
		info, err := c.GetInfo(ctx)
		switch {
		case ctx.Err() != nil:
			// 取消发生在查询途中：把取消本身交回调用方，不包成传输错误。
			return ctx.Err()
		case err != nil:
			return fmt.Errorf("headless: query kernel info: %w", err)
		case !info.MCPLoading:
			return nil
		case time.Now().After(deadline):
			hint := "check the kernel log for the MCP servers' progress"
			if info.LogPath != "" {
				hint = "see " + info.LogPath
			}
			return fmt.Errorf(
				"headless: tools were not ready after %s; MCP servers may still be starting, %s",
				limits.timeout, hint,
			)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(limits.poll):
		}
	}
}

// openSession 新建主会话，或沿用已有会话的工作目录和工具快照。
func openSession(ctx context.Context, c *client.Client, options runOptions, workingDirectory string) (*egentv2.Session, error) {
	if sessionID := strings.TrimSpace(options.SessionID); sessionID != "" {
		snapshot, _, err := c.LoadSession(ctx, sessionID)
		if err != nil {
			return nil, fmt.Errorf("load session %s: %w", sessionID, err)
		}
		session := snapshot.GetSession()
		if session.GetAgentType() == egentv2.AgentType_AGENT_TYPE_UNSPECIFIED {
			return nil, fmt.Errorf("session %s has no agent type; start a new session instead", sessionID)
		}
		return session, nil
	}
	title := options.Title
	if strings.TrimSpace(title) == "" {
		title = sessionTitle(options.Prompt)
	}
	return c.CreateSession(ctx, &egentv2.CreateSessionRequest{
		Title: title, WorkingDir: workingDirectory,
	})
}

// runTurn 先订阅再启动。共享会话可能还有其他客户端的事件，只消费本轮。
func runTurn(
	ctx context.Context,
	c *client.Client,
	request *egentv2.StartTurnRequest,
	out *printer,
) (*egentv2.Turn, *egentv2.Message, error) {
	subscription, err := c.SubscribeSession(ctx, request.GetSessionId())
	if err != nil {
		return nil, nil, fmt.Errorf("subscribe session: %w", err)
	}
	defer subscription.Close()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	// 服务端接受后会独立执行。即使此时收到信号也要拿到轮次标识才能准确取消。
	turn, err := c.StartTurn(context.WithoutCancel(ctx), request)
	if err != nil {
		return nil, nil, fmt.Errorf("start turn: %w", err)
	}
	turnID := turn.GetId()
	streamErr := out.consume(ctx, subscription, turnID)
	// 断流仍等待持久化终态。等待期间也可能收到信号，此时重新用独立上下文收尾。
	if ctx.Err() == nil {
		response, err := c.WaitTurn(ctx, turnID)
		if err == nil || ctx.Err() == nil {
			return waitResponseTurn(response), waitResponseFinal(response), errors.Join(err, streamErr)
		}
	}
	cleanup := context.WithoutCancel(ctx)
	_ = c.CancelTurn(cleanup, turnID)
	response, err := c.WaitTurn(cleanup, turnID)
	if err != nil {
		return turn, nil, errors.Join(err, streamErr)
	}
	return waitResponseTurn(response), waitResponseFinal(response), streamErr
}

// waitResponseTurn 返回等待结果里的轮次记录。
func waitResponseTurn(response *egentv2.WaitTurnResponse) *egentv2.Turn {
	if response == nil {
		return nil
	}
	return response.GetTurn()
}

// waitResponseFinal 返回等待结果里的最终助手消息。
func waitResponseFinal(response *egentv2.WaitTurnResponse) *egentv2.Message {
	if response == nil {
		return nil
	}
	return response.GetFinalMessage()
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
