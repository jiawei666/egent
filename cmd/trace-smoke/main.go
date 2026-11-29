// Command trace-smoke 使用假模型和假工具向 Langfuse 发送一条验收 trace。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/joho/godotenv"

	"github.com/jiawei666/egent/agent"
	"github.com/jiawei666/egent/contextmgr"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/observability"
)

// smokeModel 是产生工具调用和最终回答的两步骤模型。
type smokeModel struct {
	// mu 保护调用次数。
	mu sync.Mutex
	// calls 是已经开始的模型调用次数。
	calls int
}

// Generate 执行非流式调用；验收命令只使用流式接口。
func (m *smokeModel) Generate(
	context.Context,
	domain.LLMRequest,
) (domain.LLMResponse, error) {
	return domain.LLMResponse{}, fmt.Errorf("Generate is not used by trace-smoke")
}

// Stream 返回工具调用步骤或最终文本步骤。
func (m *smokeModel) Stream(
	ctx context.Context,
	_ domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	m.mu.Lock()
	m.calls++
	call := m.calls
	m.mu.Unlock()

	if call == 1 {
		if err := waitForTraceSpan(ctx); err != nil {
			return domain.LLMResponse{}, err
		}
		if err := emitDelta(onDelta, "checking the smoke tool"); err != nil {
			return domain.LLMResponse{}, err
		}
		return domain.LLMResponse{
			ID: "smoke-response-1",
			Message: domain.Message{
				Role: domain.RoleAssistant,
				Parts: []domain.ContentPart{
					domain.ToolCallPart{
						CallID:    "smoke-call-1",
						Name:      "echo",
						Arguments: json.RawMessage(`{"value":"langfuse works"}`),
					},
				},
			},
			StopReason: domain.LLMStopReasonToolCalls,
			Usage: domain.LLMUsage{
				InputTokens:  12,
				OutputTokens: 4,
				TotalTokens:  16,
			},
		}, nil
	}

	if err := waitForTraceSpan(ctx); err != nil {
		return domain.LLMResponse{}, err
	}
	if err := emitDelta(onDelta, "trace smoke completed"); err != nil {
		return domain.LLMResponse{}, err
	}
	return domain.LLMResponse{
		ID: "smoke-response-2",
		Message: domain.Message{
			Role:  domain.RoleAssistant,
			Parts: []domain.ContentPart{domain.TextPart{Text: "trace smoke completed"}},
		},
		StopReason: domain.LLMStopReasonEndTurn,
		Usage: domain.LLMUsage{
			InputTokens:  24,
			OutputTokens: 5,
			TotalTokens:  29,
		},
	}, nil
}

// waitForTraceSpan 产生可观测的非零模型耗时和 TTFT。
func waitForTraceSpan(ctx context.Context) error {
	timer := time.NewTimer(30 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// smokeEchoTool 是验收 trace 中可回显文本的工具。
type smokeEchoTool struct{}

// Definition 返回验收工具定义。
func (smokeEchoTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "echo",
		Description: "Echo a value for the observability smoke test.",
		InputSchema: json.RawMessage(
			`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`,
		),
	}
}

// Execute 解析并回显 value 参数。
func (smokeEchoTool) Execute(
	_ context.Context,
	_ domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	var input struct {
		// Value 是要回显的文本。
		Value string `json:"value"`
	}
	if err := json.Unmarshal(arguments, &input); err != nil {
		return domain.ToolResult{Content: err.Error(), IsError: true}
	}
	return domain.ToolResult{Content: input.Value}
}

// IsConcurrencySafe 报告验收工具可以并发执行。
func (smokeEchoTool) IsConcurrencySafe(json.RawMessage) bool {
	return true
}

// main 读取追踪配置并发送一条完整的两步骤 trace。
func main() {
	_ = godotenv.Load()

	endpoint := flag.String(
		"endpoint",
		envOr("EGENT_TRACE_OTLP_ENDPOINT", "http://localhost:3377/api/public/otel"),
		"Langfuse OTLP base endpoint",
	)
	publicKey := flag.String(
		"public-key",
		os.Getenv("EGENT_TRACE_PUBLIC_KEY"),
		"Langfuse public key",
	)
	secretKey := flag.String(
		"secret-key",
		os.Getenv("EGENT_TRACE_SECRET_KEY"),
		"Langfuse secret key",
	)
	serviceName := flag.String(
		"service-name",
		envOr("EGENT_TRACE_SERVICE_NAME", "egent-trace-smoke"),
		"OTel service name",
	)
	captureContent := flag.Bool(
		"capture-content",
		envBool("EGENT_TRACE_CAPTURE_CONTENT", true),
		"capture prompts, outputs, and tool content",
	)
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	provider, err := observability.New(ctx, observability.Config{
		Endpoint:       *endpoint,
		PublicKey:      *publicKey,
		SecretKey:      *secretKey,
		ServiceName:    *serviceName,
		CaptureContent: *captureContent,
		SampleRatio:    1,
	})
	if err != nil {
		log.Fatalf("create trace provider: %v", err)
	}

	runErr := run(ctx, provider)
	shutdownCtx, shutdownCancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer shutdownCancel()
	shutdownErr := provider.Shutdown(shutdownCtx)
	if runErr != nil {
		log.Fatalf("run smoke trace: %v", runErr)
	}
	if shutdownErr != nil {
		log.Fatalf("flush smoke trace: %v", shutdownErr)
	}
	fmt.Println("trace sent: session=smoke-session turn=smoke-turn")
}

// run 创建带观测中间件的 Agent 并执行一次两步骤轮次。
func run(ctx context.Context, provider *observability.Provider) error {
	contextManager, err := contextmgr.NewManager(contextmgr.Config{
		Model: domain.ModelLimits{
			ContextWindow:   128000,
			MaxOutputTokens: 4096,
		},
	})
	if err != nil {
		return fmt.Errorf("create context manager: %w", err)
	}
	tools, err := domain.NewToolRegistry(smokeEchoTool{})
	if err != nil {
		return fmt.Errorf("create tool registry: %w", err)
	}
	reActAgent, err := agent.NewReActAgent(agent.ReActConfig{
		Name:           "main",
		Instruction:    "You are the egent Langfuse smoke test.",
		ModelName:      "smoke-model",
		Model:          &smokeModel{},
		Tools:          tools,
		Middlewares:    []agent.Middleware{provider.Middleware()},
		ContextManager: contextManager,
		MaxTokens:      256,
		Streaming:      true,
	})
	if err != nil {
		return fmt.Errorf("create agent: %w", err)
	}

	stream, err := reActAgent.Turn(ctx, domain.TurnInput{
		SessionID:    "smoke-session",
		TurnID:       "smoke-turn",
		TurnSequence: 1,
		Messages: []domain.Message{
			{
				ID:   "smoke-user",
				Role: domain.RoleUser,
				Parts: []domain.ContentPart{
					domain.TextPart{Text: "Run the Langfuse smoke test."},
				},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("start turn: %w", err)
	}
	if _, err := stream.Wait(ctx); err != nil {
		return fmt.Errorf("wait turn: %w", err)
	}
	return nil
}

// emitDelta 在存在流处理器时发送一段测试增量。
func emitDelta(onDelta domain.LLMStreamHandler, text string) error {
	if onDelta == nil {
		return nil
	}
	return onDelta(domain.LLMDelta{Text: text})
}

// envOr 读取环境变量，为空时返回默认值。
func envOr(name, fallback string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	return value
}

// envBool 读取布尔环境变量，非法值时返回默认值。
func envBool(name string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return value
}

// 编译期检查验收模型实现领域模型接口。
var _ domain.LLM = (*smokeModel)(nil)

// 编译期检查验收工具实现领域工具接口。
var _ domain.Tool = smokeEchoTool{}
