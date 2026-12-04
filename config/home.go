package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// ConfigFileName 是用户配置目录中的主配置文件名。
	ConfigFileName = "config.json"
	// defaultConfigDirName 是 home 目录下的配置目录名。
	defaultConfigDirName = ".egent"
)

// ConfigDir 返回配置目录的绝对路径，固定为 ~/.egent。
//
// 目录只负责定位，是否已经创建由调用方决定。
func ConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, defaultConfigDirName), nil
}

// ConfigFile 返回配置目录中的主配置文件路径。
func ConfigFile() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ConfigFileName), nil
}

// EnsureFile 确保配置目录和配置文件存在，返回配置文件路径和是否新建。
//
// 新用户首次启动时自动写入默认模板；已有文件保持原样，不覆盖用户填写的内容。
func EnsureFile() (string, bool, error) {
	path, err := ConfigFile()
	if err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return path, false, fmt.Errorf("create config directory: %w", err)
	}

	created, err := writeTemplate(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL)
	if errors.Is(err, os.ErrExist) {
		return path, false, nil
	}
	if err != nil {
		return path, false, err
	}
	return path, created, nil
}

// InitFile 把默认配置模板写入配置目录，返回写入的文件路径。
//
// force 为 false 时拒绝覆盖已有文件，避免清空用户填写的密钥。
func InitFile(force bool) (string, error) {
	path, err := ConfigFile()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return path, fmt.Errorf("create config directory: %w", err)
	}

	flags := os.O_CREATE | os.O_WRONLY
	if force {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	if _, err := writeTemplate(path, flags); err != nil {
		if errors.Is(err, os.ErrExist) {
			return path, fmt.Errorf(
				"config file %s already exists; use --force to overwrite",
				path,
			)
		}
		return path, err
	}
	return path, nil
}

// writeTemplate 按给定标志写入配置模板，返回是否新建文件。
func writeTemplate(path string, flags int) (bool, error) {
	file, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, err
		}
		return false, fmt.Errorf("open config file: %w", err)
	}
	created := flags&os.O_EXCL != 0
	if _, err := file.WriteString(DefaultTemplate()); err != nil {
		_ = file.Close()
		return false, fmt.Errorf("write config file: %w", err)
	}
	if err := file.Close(); err != nil {
		return false, fmt.Errorf("write config file: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return false, fmt.Errorf("set config file mode: %w", err)
	}
	return created, nil
}

// DefaultTemplate 生成默认配置文件内容。
//
// 存储路径按 ~/.egent 生成，与文件实际所在目录保持一致。
// 模板里带有 // 行注释；解析时会先剥掉注释，因此用户也可以自己加行注释。
func DefaultTemplate() string {
	dir, err := ConfigDir()
	if err != nil {
		dir = "~/" + defaultConfigDirName
	}
	settings := fileSettings{
		TimeZone: ptr("local"),
		LLM: fileLLMSettings{
			Provider:      ptr(string(ProviderOpenAI)),
			SubagentModel: ptr(""),
			APIKey:        ptr(""),
			BaseURL:       ptr(""),
			WebSearch:     ptr(false),
		},
		Storage: fileStorageSettings{
			Database: ptr(shortenHome(filepath.Join(dir, "egent.db"))),
			Log:      ptr(shortenHome(filepath.Join(dir, "log", "egent.log"))),
		},
		Tools: fileToolsSettings{
			WorkDir: ptr("."),
		},
		Agent: fileAgentSettings{
			StepBudgetWarnings: ptr(defaultStepBudgetWarnings()),
		},
		Context: fileContextSettings{
			TriggerRatio:       ptr(0.80),
			HeadroomRatio:      ptr(0.05),
			RetainRatio:        ptr(0.16),
			ToolResultMaxBytes: ptr(16 * 1024),
			SummaryMaxTokens:   ptr(64 * 1024),
		},
		Observability: fileObservabilitySettings{
			Enabled:        ptr(false),
			Endpoint:       ptr("http://localhost:3377/api/public/otel"),
			PublicKey:      ptr(""),
			SecretKey:      ptr(""),
			ServiceName:    ptr("egent"),
			CaptureContent: ptr(false),
			SampleRatio:    ptr(1.0),
		},
	}

	content, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "{}\n"
	}
	return annotateTemplate(string(content)) + "\n"
}

// configModelHint 是模板里关于 llm.model 的说明。
//
// 模型名已经不是必填项：启动时按环境变量、本机选中记录、提供商模型列表的
// 顺序确定，所以模板里根本不生成这个字段，只用注释说明它可以留空。
const configModelHint = "// model 可以不填：启动时按 EGENT_LLM_MODEL > 本机选中记录 > 提供商模型列表第一项自动选择"

// annotateTemplate 往生成的 JSON 模板里插入字段说明注释。
func annotateTemplate(content string) string {
	marker := `"llm": {`
	index := strings.Index(content, marker)
	if index < 0 {
		return content
	}
	offset := strings.Index(content[index:], "\n")
	if offset < 0 {
		return content
	}
	// 与 llm 内部字段对齐：顶层键 2 空格，段内字段 4 空格。
	const indent = "    "
	insertAt := index + offset + 1
	return content[:insertAt] + indent + configModelHint + "\n" + content[insertAt:]
}

// stripJSONComments 去掉 JSON 文本里的 // 行注释。
//
// 字符串内部的 // 不受影响（例如 base_url 里的 http://）；注释到行尾结束，
// 换行本身保留，这样解析错误里的行号仍然对得上。
func stripJSONComments(content []byte) []byte {
	stripped := make([]byte, 0, len(content))
	inString := false
	escaped := false
	for index := 0; index < len(content); index++ {
		current := content[index]
		switch {
		case inString:
			stripped = append(stripped, current)
			switch {
			case escaped:
				escaped = false
			case current == '\\':
				escaped = true
			case current == '"':
				inString = false
			}
		case current == '"':
			inString = true
			stripped = append(stripped, current)
		case current == '/' && index+1 < len(content) && content[index+1] == '/':
			for index < len(content) && content[index] != '\n' {
				index++
			}
			if index < len(content) {
				stripped = append(stripped, content[index])
			}
		default:
			stripped = append(stripped, current)
		}
	}
	return stripped
}

// ptr 返回指向给定值的指针，用于构造可选配置字段。
func ptr[T any](value T) *T {
	return &value
}

// fileSettings 保存 config.json 中的可选配置，nil 表示该项未设置。
type fileSettings struct {
	// TimeZone 是会话时区名称。
	TimeZone *string `json:"timezone"`
	// LLM 是模型连接配置。
	LLM fileLLMSettings `json:"llm"`
	// Storage 是数据库和日志路径配置。
	Storage fileStorageSettings `json:"storage"`
	// Tools 是工具执行配置。
	Tools fileToolsSettings `json:"tools"`
	// Agent 是 ReAct 循环的步数预算策略。
	Agent fileAgentSettings `json:"agent"`
	// Context 是上下文管理策略。
	Context fileContextSettings `json:"context"`
	// Observability 是链路追踪配置。
	Observability fileObservabilitySettings `json:"observability"`
}

// fileLLMSettings 保存 [llm] 段的模型连接配置。
type fileLLMSettings struct {
	// Provider 是模型提供商。
	Provider *string `json:"provider"`
	// Model 是遗留的手写模型名；模板不再生成，仅在环境变量和本机选中记录
	// 都没有值时作为启动初始值。
	Model *string `json:"model,omitempty"`
	// SubagentModel 是子 Agent 使用的模型，留空时跟随主 Agent 的当前模型。
	SubagentModel *string `json:"subagent_model"`
	// APIKey 是模型访问密钥。
	APIKey *string `json:"api_key"`
	// BaseURL 是可选的自定义接口地址。
	BaseURL *string `json:"base_url"`
	// WebSearch 表示是否启用提供商原生联网搜索。
	WebSearch *bool `json:"web_search"`
}

// fileStorageSettings 保存 [storage] 段的路径配置。
type fileStorageSettings struct {
	// Database 是 SQLite 数据库路径。
	Database *string `json:"database"`
	// Log 是进程日志路径。
	Log *string `json:"log"`
}

// fileToolsSettings 保存 [tools] 段的工具配置。
type fileToolsSettings struct {
	// WorkDir 是工具的默认工作目录。
	WorkDir *string `json:"workdir"`
}

// fileAgentSettings 保存 [agent] 段的循环策略。
type fileAgentSettings struct {
	// StepBudgetWarnings 是触发步数提醒的阈值列表，末项是硬停点。
	StepBudgetWarnings *[]int `json:"step_budget_warnings"`
}

// fileContextSettings 保存 [context] 段的上下文策略。
type fileContextSettings struct {
	// TriggerRatio 是触发压缩的占用比例。
	TriggerRatio *float64 `json:"trigger_ratio"`
	// HeadroomRatio 是为输出预留的比例。
	HeadroomRatio *float64 `json:"headroom_ratio"`
	// RetainRatio 是压缩后保留的近期历史比例。
	RetainRatio *float64 `json:"retain_ratio"`
	// ToolResultMaxBytes 是单条工具结果的字节上限。
	ToolResultMaxBytes *int `json:"tool_result_max_bytes"`
	// SummaryMaxTokens 是摘要生成的输出上限。
	SummaryMaxTokens *int `json:"summary_max_tokens"`
}

// fileObservabilitySettings 保存 [observability] 段的链路追踪配置。
type fileObservabilitySettings struct {
	// Enabled 表示是否启用导出。
	Enabled *bool `json:"enabled"`
	// Endpoint 是 OTLP/HTTP 端点。
	Endpoint *string `json:"endpoint"`
	// PublicKey 是 Langfuse public key。
	PublicKey *string `json:"public_key"`
	// SecretKey 是 Langfuse secret key。
	SecretKey *string `json:"secret_key"`
	// ServiceName 是上报的服务名称。
	ServiceName *string `json:"service_name"`
	// CaptureContent 表示是否采集提示词和工具内容。
	CaptureContent *bool `json:"capture_content"`
	// SampleRatio 是根 trace 采样比例。
	SampleRatio *float64 `json:"sample_ratio"`
}

// loadFileSettings 读取并解析配置文件；文件不存在时返回空配置。
func loadFileSettings(path string) (fileSettings, error) {
	var settings fileSettings

	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return settings, nil
		}
		return settings, fmt.Errorf("read config file %s: %w", path, err)
	}

	decoder := json.NewDecoder(bytes.NewReader(stripJSONComments(content)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil {
		return fileSettings{}, fmt.Errorf("parse config file %s: %w", path, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fileSettings{}, fmt.Errorf(
			"parse config file %s: unexpected trailing content",
			path,
		)
	}
	return settings, nil
}

// pickString 按环境变量、配置文件、默认值的顺序取字符串配置。
func pickString(envValue string, fileValue *string, fallback string) string {
	if envValue != "" {
		return envValue
	}
	if fileValue != nil {
		if value := strings.TrimSpace(*fileValue); value != "" {
			return value
		}
	}
	return fallback
}

// pickBool 按环境变量、配置文件、默认值的顺序取布尔配置。
func pickBool(
	name string,
	envValue string,
	fileValue *bool,
	fallback bool,
) (bool, error) {
	if envValue != "" {
		parsed, err := strconv.ParseBool(envValue)
		if err != nil {
			return false, fmt.Errorf("%s must be a boolean", name)
		}
		return parsed, nil
	}
	if fileValue != nil {
		return *fileValue, nil
	}
	return fallback, nil
}

// pickInt 按环境变量、配置文件、默认值的顺序取正整数配置。
func pickInt(
	name string,
	envValue string,
	fileValue *int,
	fallback int,
) (int, error) {
	if envValue != "" {
		value, err := parsePositiveInt(name, envValue)
		if err != nil {
			return 0, err
		}
		return value, nil
	}
	if fileValue != nil {
		if err := validatePositiveInt(name, *fileValue); err != nil {
			return 0, err
		}
		return *fileValue, nil
	}
	return fallback, nil
}

// pickIntList 按环境变量、配置文件、默认值的顺序取整数列表配置。
func pickIntList(
	name string,
	envValue string,
	fileValue *[]int,
	fallback []int,
) ([]int, error) {
	if envValue != "" {
		return parseIntList(name, envValue)
	}
	if fileValue != nil && len(*fileValue) > 0 {
		return append([]int(nil), (*fileValue)...), nil
	}
	return append([]int(nil), fallback...), nil
}

// parseIntList 解析逗号分隔的整数列表，任一项不是整数时整条配置非法。
func parseIntList(name string, raw string) ([]int, error) {
	fields := strings.Split(raw, ",")
	values := make([]int, 0, len(fields))
	for _, field := range fields {
		value, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil {
			return nil, fmt.Errorf(
				"%s must be a comma-separated list of integers",
				name,
			)
		}
		values = append(values, value)
	}
	return values, nil
}

// pickRatio 按环境变量、配置文件、默认值的顺序取比例配置。
func pickRatio(
	name string,
	envValue string,
	fileValue *float64,
	fallback float64,
	allowZero bool,
	allowOne bool,
) (float64, error) {
	if envValue != "" {
		value, err := strconv.ParseFloat(envValue, 64)
		if err != nil {
			return 0, invalidRatioError(name, allowZero, allowOne)
		}
		if err := validateRatio(name, value, allowZero, allowOne); err != nil {
			return 0, err
		}
		return value, nil
	}
	if fileValue != nil {
		if err := validateRatio(name, *fileValue, allowZero, allowOne); err != nil {
			return 0, err
		}
		return *fileValue, nil
	}
	return fallback, nil
}

// expandUserPath 把路径开头的 ~ 展开为当前用户的 home 目录。
func expandUserPath(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, `~\`) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, path[2:])
}

// shortenHome 把 home 目录前缀替换为 ~，便于在模板中展示路径。
func shortenHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(path, prefix) {
		return "~/" + filepath.ToSlash(path[len(prefix):])
	}
	return path
}
