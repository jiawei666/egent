// Package config 从环境变量加载应用运行配置。
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Load 读取可选的 .env 文件，再读取进程环境变量；进程中已有的值优先。
func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	provider := Provider(strings.ToLower(env("EGENT_LLM_PROVIDER", "openai")))
	switch provider {
	case ProviderOpenAI, ProviderAnthropic:
	default:
		return Config{}, fmt.Errorf(
			"EGENT_LLM_PROVIDER must be %q or %q",
			ProviderOpenAI,
			ProviderAnthropic,
		)
	}

	model := env("EGENT_LLM_MODEL", "")
	if model == "" {
		return Config{}, fmt.Errorf("EGENT_LLM_MODEL is required")
	}

	apiKey := env("EGENT_LLM_API_KEY", "")
	if apiKey == "" {
		return Config{}, fmt.Errorf("EGENT_LLM_API_KEY is required")
	}

	contextWindow, _ := resolveContextWindow(model)

	webSearch := false
	if raw := env("EGENT_WEB_SEARCH_ENABLED", ""); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("EGENT_WEB_SEARCH_ENABLED must be a boolean")
		}
		webSearch = parsed
	}

	timeZone, err := loadTimeZone()
	if err != nil {
		return Config{}, err
	}

	contextConfig, err := loadContextConfig()
	if err != nil {
		return Config{}, err
	}

	observabilityConfig, err := loadObservabilityConfig()
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		TimeZone: timeZone,
		LLM: LLM{
			Provider:         provider,
			Model:            model,
			ContextWindow:    contextWindow,
			MaxTokens:        DefaultMaxTokens,
			ReasoningSummary: DefaultReasoningSummary,
			WebSearch:        webSearch,
			APIKey:           apiKey,
			BaseURL:          env("EGENT_LLM_BASE_URL", ""),
		},
		SQLite: SQLite{
			Path: env("EGENT_SQLITE_PATH", "./egent.db"),
		},
		Logging: loadLoggingConfig(),
		Tools: Tools{
			WorkingDirectory: env("EGENT_WORKDIR", "."),
		},
		Context:       contextConfig,
		Observability: observabilityConfig,
	}

	Default = cfg
	time.Local = cfg.TimeZone.Location
	return cfg, nil
}

// loadLoggingConfig 加载进程日志配置。
func loadLoggingConfig() Logging {
	return Logging{
		Path: env("EGENT_LOG_PATH", "./log/egent.log"),
	}
}

// loadObservabilityConfig 加载 Langfuse/OTLP 链路追踪配置。
func loadObservabilityConfig() (Observability, error) {
	enabled := false
	if raw := env("EGENT_TRACE_ENABLED", ""); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return Observability{}, fmt.Errorf("EGENT_TRACE_ENABLED must be a boolean")
		}
		enabled = parsed
	}

	sampleRatio := 1.0
	if raw := env("EGENT_TRACE_SAMPLE_RATE", ""); raw != "" {
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil || parsed < 0 || parsed > 1 {
			return Observability{}, fmt.Errorf(
				"EGENT_TRACE_SAMPLE_RATE must be a number in [0, 1]",
			)
		}
		sampleRatio = parsed
	}

	captureContent := false
	if raw := env("EGENT_TRACE_CAPTURE_CONTENT", ""); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return Observability{}, fmt.Errorf(
				"EGENT_TRACE_CAPTURE_CONTENT must be a boolean",
			)
		}
		captureContent = parsed
	}

	publicKey := env("EGENT_TRACE_PUBLIC_KEY", "")
	secretKey := env("EGENT_TRACE_SECRET_KEY", "")
	if (publicKey == "") != (secretKey == "") {
		return Observability{}, fmt.Errorf(
			"EGENT_TRACE_PUBLIC_KEY and EGENT_TRACE_SECRET_KEY must be set together",
		)
	}

	return Observability{
		Enabled:        enabled,
		Endpoint:       env("EGENT_TRACE_OTLP_ENDPOINT", "http://localhost:3377/api/public/otel"),
		PublicKey:      publicKey,
		SecretKey:      secretKey,
		ServiceName:    env("EGENT_TRACE_SERVICE_NAME", "egent"),
		CaptureContent: captureContent,
		SampleRatio:    sampleRatio,
	}, nil
}

// loadContextConfig 加载上下文压缩与裁剪策略。
func loadContextConfig() (Context, error) {
	triggerRatio, err := envRatio("EGENT_CONTEXT_TRIGGER_RATIO", 0.80, false)
	if err != nil {
		return Context{}, err
	}
	headroomRatio, err := envRatio("EGENT_CONTEXT_HEADROOM_RATIO", 0.05, true)
	if err != nil {
		return Context{}, err
	}
	retainRatio, err := envRatio("EGENT_CONTEXT_RETAIN_RATIO", 0.16, true)
	if err != nil {
		return Context{}, err
	}

	toolResultMaxBytes := 16 * 1024
	rawToolResultMaxBytes := env("EGENT_TOOL_RESULT_MAX_BYTES", "")
	if rawToolResultMaxBytes != "" {
		toolResultMaxBytes, err = strconv.Atoi(rawToolResultMaxBytes)
		if err != nil || toolResultMaxBytes <= 0 {
			return Context{}, fmt.Errorf(
				"EGENT_TOOL_RESULT_MAX_BYTES must be a positive integer",
			)
		}
	}

	summaryMaxTokens := 64 * 1024
	rawSummaryMaxTokens := env("EGENT_CONTEXT_SUMMARY_MAX_TOKENS", "")
	if rawSummaryMaxTokens != "" {
		summaryMaxTokens, err = strconv.Atoi(rawSummaryMaxTokens)
		if err != nil || summaryMaxTokens <= 0 {
			return Context{}, fmt.Errorf(
				"EGENT_CONTEXT_SUMMARY_MAX_TOKENS must be a positive integer",
			)
		}
	}

	return Context{
		TriggerRatio:       triggerRatio,
		HeadroomRatio:      headroomRatio,
		RetainRatio:        retainRatio,
		ToolResultMaxBytes: toolResultMaxBytes,
		SummaryMaxTokens:   summaryMaxTokens,
	}, nil
}

// envRatio 读取并校验一个比例配置。
func envRatio(name string, fallback float64, allowZero bool) (float64, error) {
	raw := env(name, "")
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil ||
		(allowZero && (value < 0 || value >= 1)) ||
		(!allowZero && (value <= 0 || value > 1)) {
		if allowZero {
			return 0, fmt.Errorf("%s must be a number in [0, 1)", name)
		}
		return 0, fmt.Errorf("%s must be a number in (0, 1]", name)
	}
	return value, nil
}

// loadTimeZone 加载会话使用的时区配置。
func loadTimeZone() (TimeZone, error) {
	name := env("EGENT_TIMEZONE", "")
	if name == "" || strings.EqualFold(name, "local") {
		return TimeZone{
			Name:     time.Local.String(),
			Location: time.Local,
		}, nil
	}

	location, err := time.LoadLocation(name)
	if err != nil {
		return TimeZone{}, fmt.Errorf("EGENT_TIMEZONE is invalid: %w", err)
	}
	return TimeZone{
		Name:     name,
		Location: location,
	}, nil
}

// env 读取去除首尾空白的环境变量，并在为空时返回默认值。
func env(name string, fallback string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	return value
}
