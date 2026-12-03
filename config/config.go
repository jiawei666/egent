// Package config 从用户配置目录、.env 和环境变量加载应用运行配置。
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Load 读取用户配置和进程环境变量。
//
// 开发模式：当前目录 .env 含 EGENT_ 变量时只使用 .env 和进程环境变量。
// 用户模式：没有上述 .env 时读取 ~/.egent/config.json，缺失时自动创建模板。
// 两种模式下进程环境变量都优先，空字符串视为未设置。
func Load() (Config, error) {
	configDir, err := ConfigDir()
	if err != nil {
		return Config{}, err
	}
	configPath := filepath.Join(configDir, ConfigFileName)

	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	// 当前目录的 .env 含 EGENT_ 变量时视为仓库内开发环境：只读 .env 和进程环境
	// 变量，不读取、也不自动创建 ~/.egent/config.json。
	settings := fileSettings{}
	if !hasEgentDotEnv() {
		// 新用户首次启动自动创建目录和模板；创建失败不阻断纯环境变量启动。
		if _, _, err := EnsureFile(); err != nil {
			slog.Warn("create config template failed", "path", configPath, "error", err)
		}
		settings, err = loadFileSettings(configPath)
		if err != nil {
			return Config{}, err
		}
	}

	provider := Provider(strings.ToLower(pickString(
		env("EGENT_LLM_PROVIDER", ""),
		settings.LLM.Provider,
		string(ProviderOpenAI),
	)))
	switch provider {
	case ProviderOpenAI, ProviderAnthropic:
	default:
		return Config{}, fmt.Errorf(
			"llm.provider must be %q or %q",
			ProviderOpenAI,
			ProviderAnthropic,
		)
	}

	model := pickString(
		env("EGENT_LLM_MODEL", ""),
		settings.LLM.Model,
		"",
	)
	apiKey := pickString(
		env("EGENT_LLM_API_KEY", ""),
		settings.LLM.APIKey,
		"",
	)
	// 新用户拿到的是空模板，一次说清缺哪几项、改哪个文件，比逐个字段报错
	// 更容易照着做；这里也是安装后唯一能看到引导的地方。
	if model == "" || apiKey == "" {
		return Config{}, missingLLMConfigError(configPath, model == "", apiKey == "")
	}

	webSearch, err := pickBool(
		"llm.web_search",
		env("EGENT_WEB_SEARCH_ENABLED", ""),
		settings.LLM.WebSearch,
		false,
	)
	if err != nil {
		return Config{}, err
	}

	timeZone, err := loadTimeZone(pickString(
		env("EGENT_TIMEZONE", ""),
		settings.TimeZone,
		"",
	))
	if err != nil {
		return Config{}, err
	}

	contextConfig, err := loadContextConfig(settings.Context)
	if err != nil {
		return Config{}, err
	}

	agentConfig, err := loadAgentConfig(settings.Agent)
	if err != nil {
		return Config{}, err
	}

	observabilityConfig, err := loadObservabilityConfig(settings.Observability)
	if err != nil {
		return Config{}, err
	}

	mcpConfig, err := loadMCPConfig(configDir)
	if err != nil {
		return Config{}, err
	}

	databasePath := expandUserPath(pickString(
		env("EGENT_SQLITE_PATH", ""),
		settings.Storage.Database,
		filepath.Join(configDir, "egent.db"),
	))
	contextWindow, _ := resolveContextWindow(model)

	cfg := Config{
		Dir:      configDir,
		File:     configPath,
		TimeZone: timeZone,
		LLM: LLM{
			Provider:         provider,
			Model:            model,
			ContextWindow:    contextWindow,
			MaxTokens:        DefaultMaxTokens,
			ReasoningSummary: DefaultReasoningSummary,
			WebSearch:        webSearch,
			APIKey:           apiKey,
			BaseURL:          pickString(env("EGENT_LLM_BASE_URL", ""), settings.LLM.BaseURL, ""),
		},
		SQLite: SQLite{
			Path: databasePath,
		},
		Logging: loadLoggingConfig(
			settings.Storage.Log,
			filepath.Join(configDir, "log", "egent.log"),
		),
		Tools: Tools{
			WorkingDirectory: expandUserPath(pickString(
				env("EGENT_WORKDIR", ""),
				settings.Tools.WorkDir,
				".",
			)),
		},
		Context:       contextConfig,
		Agent:         agentConfig,
		Observability: observabilityConfig,
		MCP:           mcpConfig,
	}

	Default = cfg
	time.Local = cfg.TimeZone.Location
	return cfg, nil
}

// loadLoggingConfig 加载进程日志配置。
func loadLoggingConfig(fileValue *string, defaultPath string) Logging {
	return Logging{
		Path: expandUserPath(pickString(
			env("EGENT_LOG_PATH", ""),
			fileValue,
			defaultPath,
		)),
	}
}

// loadObservabilityConfig 加载 Langfuse/OTLP 链路追踪配置。
func loadObservabilityConfig(settings fileObservabilitySettings) (Observability, error) {
	enabled, err := pickBool(
		"observability.enabled",
		env("EGENT_TRACE_ENABLED", ""),
		settings.Enabled,
		false,
	)
	if err != nil {
		return Observability{}, err
	}

	sampleRatio, err := pickRatio(
		"observability.sample_ratio",
		env("EGENT_TRACE_SAMPLE_RATE", ""),
		settings.SampleRatio,
		1.0,
		true,
		true,
	)
	if err != nil {
		return Observability{}, err
	}

	captureContent, err := pickBool(
		"observability.capture_content",
		env("EGENT_TRACE_CAPTURE_CONTENT", ""),
		settings.CaptureContent,
		false,
	)
	if err != nil {
		return Observability{}, err
	}

	publicKey := pickString(
		env("EGENT_TRACE_PUBLIC_KEY", ""),
		settings.PublicKey,
		"",
	)
	secretKey := pickString(
		env("EGENT_TRACE_SECRET_KEY", ""),
		settings.SecretKey,
		"",
	)
	if (publicKey == "") != (secretKey == "") {
		return Observability{}, fmt.Errorf(
			"observability.public_key and observability.secret_key must be set together",
		)
	}

	return Observability{
		Enabled: enabled,
		Endpoint: pickString(
			env("EGENT_TRACE_OTLP_ENDPOINT", ""),
			settings.Endpoint,
			"http://localhost:3377/api/public/otel",
		),
		PublicKey:      publicKey,
		SecretKey:      secretKey,
		ServiceName:    pickString(env("EGENT_TRACE_SERVICE_NAME", ""), settings.ServiceName, "egent"),
		CaptureContent: captureContent,
		SampleRatio:    sampleRatio,
	}, nil
}

// loadAgentConfig 加载 ReAct 循环的步数预算策略。
func loadAgentConfig(settings fileAgentSettings) (Agent, error) {
	warnings, err := pickIntList(
		"agent.step_budget_warnings",
		env("EGENT_AGENT_STEP_BUDGET_WARNINGS", ""),
		settings.StepBudgetWarnings,
		defaultStepBudgetWarnings(),
	)
	if err != nil {
		return Agent{}, err
	}
	if err := validateStepBudgetWarnings(warnings); err != nil {
		return Agent{}, err
	}
	return Agent{StepBudgetWarnings: warnings}, nil
}

// loadContextConfig 加载上下文压缩与裁剪策略。
func loadContextConfig(settings fileContextSettings) (Context, error) {
	triggerRatio, err := pickRatio(
		"context.trigger_ratio",
		env("EGENT_CONTEXT_TRIGGER_RATIO", ""),
		settings.TriggerRatio,
		0.80,
		false,
		true,
	)
	if err != nil {
		return Context{}, err
	}
	headroomRatio, err := pickRatio(
		"context.headroom_ratio",
		env("EGENT_CONTEXT_HEADROOM_RATIO", ""),
		settings.HeadroomRatio,
		0.05,
		true,
		false,
	)
	if err != nil {
		return Context{}, err
	}
	retainRatio, err := pickRatio(
		"context.retain_ratio",
		env("EGENT_CONTEXT_RETAIN_RATIO", ""),
		settings.RetainRatio,
		0.16,
		true,
		false,
	)
	if err != nil {
		return Context{}, err
	}

	toolResultMaxBytes, err := pickInt(
		"context.tool_result_max_bytes",
		env("EGENT_TOOL_RESULT_MAX_BYTES", ""),
		settings.ToolResultMaxBytes,
		16*1024,
	)
	if err != nil {
		return Context{}, err
	}

	summaryMaxTokens, err := pickInt(
		"context.summary_max_tokens",
		env("EGENT_CONTEXT_SUMMARY_MAX_TOKENS", ""),
		settings.SummaryMaxTokens,
		64*1024,
	)
	if err != nil {
		return Context{}, err
	}

	return Context{
		TriggerRatio:       triggerRatio,
		HeadroomRatio:      headroomRatio,
		RetainRatio:        retainRatio,
		ToolResultMaxBytes: toolResultMaxBytes,
		SummaryMaxTokens:   summaryMaxTokens,
	}, nil
}

// parsePositiveInt 解析并校验环境变量中的正整数配置。
func parsePositiveInt(name string, raw string) (int, error) {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	if err := validatePositiveInt(name, value); err != nil {
		return 0, err
	}
	return value, nil
}

// validatePositiveInt 校验配置值是否为正整数。
func validatePositiveInt(name string, value int) error {
	if value <= 0 {
		return fmt.Errorf("%s must be a positive integer", name)
	}
	return nil
}

// validateStepBudgetWarnings 校验步数提醒阈值：非空、每项至少为 2、严格递增。
func validateStepBudgetWarnings(values []int) error {
	if len(values) == 0 {
		return fmt.Errorf("agent.step_budget_warnings must not be empty")
	}
	previous := 1
	for _, value := range values {
		if value < 2 {
			return fmt.Errorf(
				"agent.step_budget_warnings must only contain integers >= 2",
			)
		}
		if value <= previous {
			return fmt.Errorf(
				"agent.step_budget_warnings must be strictly increasing",
			)
		}
		previous = value
	}
	return nil
}

// validateRatio 校验比例配置的取值范围。
func validateRatio(name string, value float64, allowZero bool, allowOne bool) error {
	if value < 0 || value > 1 {
		return invalidRatioError(name, allowZero, allowOne)
	}
	if value == 0 && !allowZero {
		return invalidRatioError(name, allowZero, allowOne)
	}
	if value == 1 && !allowOne {
		return invalidRatioError(name, allowZero, allowOne)
	}
	return nil
}

// invalidRatioError 生成比例配置的取值范围错误。
func invalidRatioError(name string, allowZero bool, allowOne bool) error {
	lower := "("
	if allowZero {
		lower = "["
	}
	upper := "]"
	if !allowOne {
		upper = ")"
	}
	return fmt.Errorf("%s must be a number in %s0, 1%s", name, lower, upper)
}

// loadTimeZone 加载会话使用的时区配置。
func loadTimeZone(name string) (TimeZone, error) {
	if name == "" || strings.EqualFold(name, "local") {
		return TimeZone{
			Name:     time.Local.String(),
			Location: time.Local,
		}, nil
	}

	location, err := time.LoadLocation(name)
	if err != nil {
		return TimeZone{}, fmt.Errorf("timezone is invalid: %w", err)
	}
	return TimeZone{
		Name:     name,
		Location: location,
	}, nil
}

// hasEgentDotEnv 报告当前目录的 .env 是否包含 EGENT_ 配置项。
func hasEgentDotEnv() bool {
	parsed, err := godotenv.Read(".env")
	if err != nil {
		return false
	}
	for name := range parsed {
		if strings.HasPrefix(name, "EGENT_") {
			return true
		}
	}
	return false
}

// env 读取去除首尾空白的环境变量，并在为空时返回默认值。
func env(name string, fallback string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	return value
}

// missingLLMConfigError 汇总缺失的模型配置项，给出可以直接照做的引导。
func missingLLMConfigError(path string, missingModel bool, missingKey bool) error {
	fields := make([]string, 0, 2)
	envNames := make([]string, 0, 2)
	if missingModel {
		fields = append(fields, "llm.model")
		envNames = append(envNames, "EGENT_LLM_MODEL")
	}
	if missingKey {
		fields = append(fields, "llm.api_key")
		envNames = append(envNames, "EGENT_LLM_API_KEY")
	}
	return fmt.Errorf(
		"还没有配置模型\n"+
			"  配置文件：%s\n"+
			"  需要填写：%s\n"+
			"  也可以改用环境变量：%s",
		path,
		strings.Join(fields, "、"),
		strings.Join(envNames, "、"),
	)
}
