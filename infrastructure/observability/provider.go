// Package observability 将 egent 轮次导出为 OpenTelemetry trace。
package observability

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/application/model"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
)

const (
	// defaultServiceName 是未指定服务名时写入 OTel resource 的名称。
	defaultServiceName = "egent"
	// tracerName 是 egent 内部 tracer 的稳定名称。
	tracerName = "github.com/jiawei666/egent/infrastructure/observability"
	// langfuseIngestionVersion 是 Langfuse v4 OTLP 接入协议版本。
	langfuseIngestionVersion = "4"
)

// Config 配置 Langfuse OTLP/HTTP trace 导出。
type Config struct {
	// Endpoint 是 Langfuse OTLP 基础地址，也可直接填写完整 traces 地址。
	Endpoint string
	// PublicKey 是 Langfuse 项目的 public key。
	PublicKey string
	// SecretKey 是 Langfuse 项目的 secret key。
	SecretKey string
	// ServiceName 是写入 OTel resource 的服务名称。
	ServiceName string
	// CaptureContent 表示是否采集提示词、模型输出和工具内容。
	CaptureContent bool
	// SampleRatio 是根 trace 的采样比例，范围是 [0, 1]。
	SampleRatio float64
}

// Provider 持有 trace 导出器、采样器和供 Agent 使用的中间件。
type Provider struct {
	// tracerProvider 是负责采样、批处理和导出的 OTel TracerProvider。
	tracerProvider *sdktrace.TracerProvider
	// middleware 是绑定当前 Provider 的 Agent 中间件。
	middleware agent.Middleware
	// tracer 是用于包装旁路模型调用的 tracer。
	tracer trace.Tracer
	// captureContent 表示是否采集旁路模型调用内容。
	captureContent bool
}

// New 创建 Langfuse OTLP/HTTP trace Provider。
func New(ctx context.Context, config Config) (*Provider, error) {
	if ctx == nil {
		return nil, fmt.Errorf("observability: context is nil")
	}
	if config.SampleRatio < 0 || config.SampleRatio > 1 {
		return nil, fmt.Errorf("observability: sample ratio must be in [0, 1]")
	}
	if (config.PublicKey == "") != (config.SecretKey == "") {
		return nil, fmt.Errorf(
			"observability: public key and secret key must be set together",
		)
	}

	endpoint, err := normalizeEndpoint(config.Endpoint)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"x-langfuse-ingestion-version": langfuseIngestionVersion,
	}
	if config.PublicKey != "" {
		credentials := base64.StdEncoding.EncodeToString(
			[]byte(config.PublicKey + ":" + config.SecretKey),
		)
		headers["Authorization"] = "Basic " + credentials
	}

	exporter, err := otlptracehttp.New(
		ctx,
		otlptracehttp.WithEndpointURL(endpoint),
		otlptracehttp.WithHeaders(headers),
	)
	if err != nil {
		return nil, fmt.Errorf("observability: create OTLP exporter: %w", err)
	}

	serviceName := strings.TrimSpace(config.ServiceName)
	if serviceName == "" {
		serviceName = defaultServiceName
	}
	resourceAttributes := resource.NewSchemaless(
		attribute.String("service.name", serviceName),
	)
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithSampler(
			sdktrace.ParentBased(sdktrace.TraceIDRatioBased(config.SampleRatio)),
		),
		sdktrace.WithResource(resourceAttributes),
	)
	tracer := tracerProvider.Tracer(tracerName)

	return &Provider{
		tracerProvider: tracerProvider,
		middleware:     newMiddleware(tracer, config.CaptureContent),
		tracer:         tracer,
		captureContent: config.CaptureContent,
	}, nil
}

// Middleware 返回记录 Agent、Step、模型和工具 span 的中间件。
func (p *Provider) Middleware() agent.Middleware {
	if p == nil {
		return agent.BaseMiddleware{}
	}
	return p.middleware
}

// WrapLLM 为不经过 ReAct 模型中间件的旁路调用增加 generation span。
//
// spanName 是外部指定的 span 名称；为空时使用默认模型调用名称。上下文压缩
// 摘要器应使用该方法包装其模型。主模型已经由 Middleware 记录，不应再额外
// 包装，否则会产生重复 generation。
func (p *Provider) WrapLLM(llm model.LLM, spanName string) model.LLM {
	if p == nil || llm == nil || p.tracer == nil {
		return llm
	}
	tracing := &tracingMiddleware{
		tracer:         p.tracer,
		captureContent: p.captureContent,
	}
	return &tracedLLM{
		generate: tracing.wrapModel(func(
			ctx context.Context,
			request agentmodel.LLMRequest,
			_ model.LLMStreamHandler,
		) (model.LLMResponse, error) {
			return llm.Generate(ctx, request)
		}, spanName),
		stream: tracing.wrapModel(func(
			ctx context.Context,
			request agentmodel.LLMRequest,
			onDelta model.LLMStreamHandler,
		) (model.LLMResponse, error) {
			return llm.Stream(ctx, request, onDelta)
		}, spanName),
	}
}

// ForceFlush 立即导出当前已结束但仍在批处理队列中的 span。
func (p *Provider) ForceFlush(ctx context.Context) error {
	if p == nil || p.tracerProvider == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := p.tracerProvider.ForceFlush(ctx); err != nil {
		return fmt.Errorf("observability: force flush traces: %w", err)
	}
	return nil
}

// Shutdown 停止接收新 span，并在超时前导出剩余数据。
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil || p.tracerProvider == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := p.tracerProvider.Shutdown(ctx); err != nil {
		return fmt.Errorf("observability: shutdown tracer provider: %w", err)
	}
	return nil
}

// normalizeEndpoint 校验 OTLP 地址并补齐标准 traces 路径。
func normalizeEndpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("observability: OTLP endpoint is required")
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("observability: parse OTLP endpoint: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("observability: OTLP endpoint scheme must be http or https")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("observability: OTLP endpoint host is required")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf(
			"observability: OTLP endpoint must not contain credentials, query, or fragment",
		)
	}

	path := strings.TrimRight(parsed.Path, "/")
	if !strings.HasSuffix(path, "/v1/traces") {
		path += "/v1/traces"
	}
	parsed.Path = path
	parsed.RawPath = ""
	return parsed.String(), nil
}
