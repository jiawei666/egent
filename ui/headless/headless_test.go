package headless

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// textLLM 是返回固定正文的测试模型。
type textLLM struct{}

// Generate 返回固定文本响应。
func (textLLM) Generate(
	context.Context,
	domain.LLMRequest,
) (domain.LLMResponse, error) {
	return textResponse(), nil
}

// Stream 交付一段正文增量后返回固定响应。
func (textLLM) Stream(
	_ context.Context,
	_ domain.LLMRequest,
	handler domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	if err := handler(domain.LLMDelta{Text: "done"}); err != nil {
		return domain.LLMResponse{}, err
	}
	return textResponse(), nil
}

// blockingLLM 是阻塞到上下文取消的测试模型。
type blockingLLM struct {
	// started 在模型开始输出时关闭。
	started chan struct{}
	// once 保证 started 只关闭一次。
	once sync.Once
}

// Generate 等待上下文结束并返回取消原因。
func (l *blockingLLM) Generate(
	ctx context.Context,
	_ domain.LLMRequest,
) (domain.LLMResponse, error) {
	l.once.Do(func() { close(l.started) })
	<-ctx.Done()
	return domain.LLMResponse{}, ctx.Err()
}

// Stream 等待上下文结束并返回取消原因。
func (l *blockingLLM) Stream(
	ctx context.Context,
	_ domain.LLMRequest,
	_ domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	l.once.Do(func() { close(l.started) })
	<-ctx.Done()
	return domain.LLMResponse{}, ctx.Err()
}

// textResponse 构造固定终态响应。
func textResponse() domain.LLMResponse {
	return domain.LLMResponse{
		Message: domain.Message{
			Role:  domain.RoleAssistant,
			Parts: []domain.ContentPart{domain.TextPart{Text: "done"}},
		},
		StopReason: domain.LLMStopReasonEndTurn,
	}
}

// newTestManager 用指定模型注册主 Agent 的内存 Runtime。
func newTestManager(t *testing.T, model domain.LLM) *runtime.Manager {
	t.Helper()
	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   1_000_000,
			MaxOutputTokens: 64_000,
		},
	})
	if err != nil {
		t.Fatalf("contextmgr.NewManager() error = %v", err)
	}
	testAgent, err := agent.NewReActAgent(agent.ReActConfig{
		Model:          model,
		ContextManager: contextManager,
		Streaming:      true,
	})
	if err != nil {
		t.Fatalf("NewReActAgent() error = %v", err)
	}
	manager := runtime.NewManager()
	if err := manager.RegisterAgent(runtime.AgentRegistration{
		Type:  domain.AgentTypeMain,
		Agent: testAgent,
	}); err != nil {
		t.Fatalf("RegisterAgent() error = %v", err)
	}
	return manager
}

// userMessage 构造一条用户文本消息。
func userMessage(text string) domain.Message {
	return domain.Message{
		Role:  domain.RoleUser,
		Parts: []domain.ContentPart{domain.TextPart{Text: text}},
	}
}

// TestRunWithoutPromptFails 验证缺少提示词时不启动装配。
func TestRunWithoutPromptFails(t *testing.T) {
	t.Parallel()

	if err := Run(context.Background(), Options{}); err == nil {
		t.Fatal("Run() without prompt should fail")
	}
}

// TestSessionTitle 验证标题取首行并截断超长内容。
func TestSessionTitle(t *testing.T) {
	t.Parallel()

	if got := sessionTitle("  第一行\n第二行"); got != "第一行" {
		t.Fatalf("title = %q, want 第一行", got)
	}
	long := strings.Repeat("长", maxTitleRunes+5)
	got := sessionTitle(long)
	if runes := []rune(got); len(runes) != maxTitleRunes+1 {
		t.Fatalf("truncated rune count = %d, want %d", len(runes), maxTitleRunes+1)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("truncated title = %q, want ellipsis suffix", got)
	}
}

// TestOpenSessionCreatesSession 验证没有会话标识时新建会话并派生标题。
func TestOpenSessionCreatesSession(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, textLLM{})
	session, err := openSession(
		context.Background(),
		manager,
		Options{Prompt: "修复构建失败"},
		"/tmp/workspace",
		"instruction",
	)
	if err != nil {
		t.Fatalf("openSession() error = %v", err)
	}
	if session.ID == "" {
		t.Fatal("session ID is empty")
	}
	if session.Title != "修复构建失败" {
		t.Fatalf("session title = %q, want 修复构建失败", session.Title)
	}
	if session.AgentType != domain.AgentTypeMain {
		t.Fatalf("session agent type = %q, want main", session.AgentType)
	}
	if session.WorkingDir != "/tmp/workspace" {
		t.Fatalf("session working dir = %q, want /tmp/workspace", session.WorkingDir)
	}
}

// TestOpenSessionRejectsUnknownSession 验证继续未知会话时返回错误。
func TestOpenSessionRejectsUnknownSession(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, textLLM{})
	_, err := openSession(
		context.Background(),
		manager,
		Options{Prompt: "继续", SessionID: "session-missing"},
		"/tmp/workspace",
		"instruction",
	)
	if err == nil {
		t.Fatal("openSession() with unknown session should fail")
	}
	if !strings.Contains(err.Error(), "session-missing") {
		t.Fatalf("error = %v, want session id in message", err)
	}
}

// TestRunTurnStreamsEventsAndCompletes 验证轮次按序交付事件并输出正文。
func TestRunTurnStreamsEventsAndCompletes(t *testing.T) {
	t.Parallel()

	manager := newTestManager(t, textLLM{})
	session, err := manager.CreateSession(
		context.Background(),
		runtime.CreateSessionRequest{AgentType: domain.AgentTypeMain},
	)
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	var stdout, stderr bytes.Buffer
	out := &printer{stdout: &stdout, stderr: &stderr}
	outcome, err := runTurn(
		context.Background(),
		manager,
		session,
		domain.TurnInput{Messages: []domain.Message{userMessage("hello")}},
		out,
	)
	if err != nil {
		t.Fatalf("runTurn() error = %v", err)
	}
	if outcome.Status != runtime.TurnCompleted {
		t.Fatalf("outcome status = %q, want completed", outcome.Status)
	}
	if outcome.Info.SessionID != session.ID {
		t.Fatalf("session id = %q, want %q", outcome.Info.SessionID, session.ID)
	}
	if outcome.Info.TurnSequence != 1 {
		t.Fatalf("turn sequence = %d, want 1", outcome.Info.TurnSequence)
	}
	if got := stdout.String(); got != "done" {
		t.Fatalf("stdout = %q, want done", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

// TestRunTurnCancelsOnContextDone 验证上下文取消会结束运行中的轮次。
func TestRunTurnCancelsOnContextDone(t *testing.T) {
	t.Parallel()

	model := &blockingLLM{started: make(chan struct{})}
	manager := newTestManager(t, model)
	session, err := manager.CreateSession(
		context.Background(),
		runtime.CreateSessionRequest{AgentType: domain.AgentTypeMain},
	)
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type result struct {
		// outcome 是轮次终态。
		outcome runtime.TurnOutcome
		// err 是运行返回的错误。
		err error
	}
	done := make(chan result, 1)
	go func() {
		outcome, runErr := runTurn(
			ctx,
			manager,
			session,
			domain.TurnInput{Messages: []domain.Message{userMessage("hello")}},
			&printer{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}},
		)
		done <- result{outcome: outcome, err: runErr}
	}()

	select {
	case <-model.started:
	case <-time.After(3 * time.Second):
		t.Fatal("model did not start")
	}
	cancel()

	select {
	case res := <-done:
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("runTurn() error = %v, want context.Canceled", res.err)
		}
		// 取消与模型返回取消错误是两条结算路径，终态可能是 canceled 或 failed。
		if res.outcome.Status != runtime.TurnCanceled &&
			res.outcome.Status != runtime.TurnFailed {
			t.Fatalf(
				"outcome status = %q, want canceled or failed",
				res.outcome.Status,
			)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runTurn() did not return after cancellation")
	}
}

// TestPrinterStreamsTextAndToolEvents 验证正文写标准输出、过程写标准错误。
func TestPrinterStreamsTextAndToolEvents(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	out := &printer{stdout: &stdout, stderr: &stderr, verbose: true}
	out.handle(runtime.SessionEvent{Event: domain.TurnEvent{
		Type:  domain.EventModelDelta,
		Delta: &domain.LLMDelta{Text: "hello"},
	}})
	out.handle(runtime.SessionEvent{Event: domain.TurnEvent{
		Type:     domain.EventToolStarted,
		ToolCall: &domain.ToolCallPart{Name: "bash"},
	}})
	out.handle(runtime.SessionEvent{Event: domain.TurnEvent{
		Type:       domain.EventToolCompleted,
		ToolCall:   &domain.ToolCallPart{Name: "bash"},
		ToolResult: &domain.ToolResult{IsError: true},
	}})
	out.finish()

	if got := stdout.String(); got != "hello\n" {
		t.Fatalf("stdout = %q, want %q", got, "hello\n")
	}
	if !strings.Contains(stderr.String(), "[tool] bash\n") {
		t.Fatalf("stderr = %q, want tool start line", stderr.String())
	}
	if !strings.Contains(stderr.String(), "[tool] bash error") {
		t.Fatalf("stderr = %q, want tool error line", stderr.String())
	}
}

// TestPrinterFinishStderrEndsLine 验证推理摘要后补换行，终态行不会被黏住。
func TestPrinterFinishStderrEndsLine(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	out := &printer{stdout: &stdout, stderr: &stderr, verbose: true}
	out.handle(runtime.SessionEvent{Event: domain.TurnEvent{
		Type:  domain.EventModelDelta,
		Delta: &domain.LLMDelta{ReasoningSummary: "thinking"},
	}})
	out.finishStderr()

	if got := stderr.String(); got != "thinking\n" {
		t.Fatalf("stderr = %q, want %q", got, "thinking\n")
	}

	// 已经以换行结尾时不再重复补空行。
	stderr.Reset()
	out.finishStderr()
	out.finishStderr()
	if got := stderr.String(); got != "" {
		t.Fatalf("stderr = %q, want no extra newline", got)
	}
}

// TestPrinterQuietByDefault 验证非 verbose 模式不输出工具事件。
func TestPrinterQuietByDefault(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	out := &printer{stdout: &stdout, stderr: &stderr}
	out.handle(runtime.SessionEvent{Event: domain.TurnEvent{
		Type:     domain.EventToolStarted,
		ToolCall: &domain.ToolCallPart{Name: "bash"},
	}})
	out.finish()

	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

// TestPrinterSkipsEmptyText 验证只有推理增量时不写正文。
func TestPrinterSkipsEmptyText(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	out := &printer{stdout: &stdout, stderr: &stderr}
	out.handle(runtime.SessionEvent{Event: domain.TurnEvent{
		Type:  domain.EventModelDelta,
		Delta: &domain.LLMDelta{Reasoning: "thinking"},
	}})
	out.finish()

	if out.wroteText {
		t.Fatal("wroteText = true, want false for reasoning-only delta")
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

// TestScrubHeadlessEnvHidesVariablesFromChild 验证无头开关变量不会被工具子进程继承。
//
// 如果 bash 工具在仓库内执行 `go test ./...` 时仍能读到 EGENT_HEADLESS_PROMPT，
// 测试入口就会再启动一整套嵌套的无头运行。
func TestScrubHeadlessEnvHidesVariablesFromChild(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("子进程环境断言依赖 sh")
	}
	for _, name := range headlessEnvVars {
		t.Setenv(name, "value")
	}

	scrubHeadlessEnv()

	for _, name := range headlessEnvVars {
		if value, ok := os.LookupEnv(name); ok {
			t.Fatalf("os.LookupEnv(%q) = %q, want unset", name, value)
		}
	}

	command := exec.Command("sh", "-c", "printenv EGENT_HEADLESS_PROMPT || echo unset")
	output, err := command.Output()
	if err != nil {
		t.Fatalf("sh -c printenv error = %v", err)
	}
	if got := strings.TrimSpace(string(output)); got != "unset" {
		t.Fatalf("子进程读到 EGENT_HEADLESS_PROMPT = %q, want unset", got)
	}
}

// TestRun 用真实装配执行一次无头轮次，供资源占用采样和端到端验证使用。
//
// 默认跳过，设置提示词后才运行：
//
//	EGENT_HEADLESS_PROMPT="修复构建失败" go test ./ui/headless -run TestRun -v -timeout 0
//
// 加 -v 或 EGENT_HEADLESS_VERBOSE=1 会把工具调用与推理摘要写到标准错误；
// EGENT_HEADLESS_SESSION 指定继续的会话；EGENT_SQLITE_PATH 与 EGENT_LOG_PATH
// 可指定数据库和日志，未设置时沿用配置加载结果。
func TestRun(t *testing.T) {
	prompt := strings.TrimSpace(os.Getenv("EGENT_HEADLESS_PROMPT"))
	if prompt == "" {
		t.Skip("未设置 EGENT_HEADLESS_PROMPT，跳过真实无头运行")
	}

	err := Run(context.Background(), Options{
		Prompt:    prompt,
		Title:     os.Getenv("EGENT_HEADLESS_TITLE"),
		SessionID: os.Getenv("EGENT_HEADLESS_SESSION"),
		Verbose:   testing.Verbose() || os.Getenv("EGENT_HEADLESS_VERBOSE") != "",
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}
