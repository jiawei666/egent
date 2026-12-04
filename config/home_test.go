package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestMain 把测试使用的 home 指向临时目录，避免读到开发者本机的配置。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "egent-config-test-")
	if err != nil {
		panic(err)
	}
	restoreHome := setTestHome(dir)

	code := m.Run()

	restoreHome()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// setTestHome 覆盖 home 目录相关环境变量，返回恢复函数。
func setTestHome(dir string) func() {
	names := []string{"HOME", "USERPROFILE"}
	previous := make(map[string]string, len(names))
	for _, name := range names {
		previous[name] = os.Getenv(name)
		if err := os.Setenv(name, dir); err != nil {
			panic(err)
		}
	}
	return func() {
		for _, name := range names {
			_ = os.Setenv(name, previous[name])
		}
	}
}

// clearEgentEnvironment 清理所有配置环境变量，保证只验证目标来源。
func clearEgentEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"EGENT_TIMEZONE",
		"EGENT_LLM_PROVIDER",
		"EGENT_LLM_MODEL",
		"EGENT_LLM_SUBAGENT_MODEL",
		"EGENT_LLM_API_KEY",
		"EGENT_LLM_BASE_URL",
		"EGENT_WEB_SEARCH_ENABLED",
		"EGENT_SQLITE_PATH",
		"EGENT_LOG_PATH",
		"EGENT_WORKDIR",
		"EGENT_CONTEXT_TRIGGER_RATIO",
		"EGENT_CONTEXT_HEADROOM_RATIO",
		"EGENT_CONTEXT_RETAIN_RATIO",
		"EGENT_TOOL_RESULT_MAX_BYTES",
		"EGENT_CONTEXT_SUMMARY_MAX_TOKENS",
		"EGENT_TRACE_ENABLED",
		"EGENT_TRACE_OTLP_ENDPOINT",
		"EGENT_TRACE_PUBLIC_KEY",
		"EGENT_TRACE_SECRET_KEY",
		"EGENT_TRACE_SERVICE_NAME",
		"EGENT_TRACE_CAPTURE_CONTENT",
		"EGENT_TRACE_SAMPLE_RATE",
	} {
		t.Setenv(name, "")
	}
}

// withConfigDir 把 home 指向临时目录并返回 ~/.egent 路径。
func withConfigDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return filepath.Join(home, defaultConfigDirName)
}

// writeConfigFile 在配置目录写入 config.json。
func writeConfigFile(t *testing.T, dir string, content string) string {
	t.Helper()
	path := filepath.Join(dir, ConfigFileName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create config dir error = %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config file error = %v", err)
	}
	return path
}

// TestConfigDirUsesHome 验证配置目录固定为当前 home 下的 .egent。
func TestConfigDirUsesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	got, err := ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir() error = %v", err)
	}
	if want := filepath.Join(home, defaultConfigDirName); got != want {
		t.Fatalf("ConfigDir() = %q, want %q", got, want)
	}
}

// TestLoadReadsConfigFile 验证 config.json 的各段配置生效。
func TestLoadReadsConfigFile(t *testing.T) {
	clearEgentEnvironment(t)
	dir := withConfigDir(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir() error = %v", err)
	}
	logPath := filepath.Join(dir, "logs", "egent.log")
	workDir := filepath.Join(dir, "work")
	writeConfigFile(t, dir, `{
  "timezone": "UTC",
  "llm": {
    "provider": "anthropic",
    "model": "claude-test",
    "api_key": "file-key",
    "base_url": "https://example.test",
    "web_search": true
  },
  "storage": {
    "database": "~/egent-test/egent.db",
    "log": "`+logPath+`"
  },
  "tools": {
    "workdir": "`+workDir+`"
  },
  "context": {
    "trigger_ratio": 0.5,
    "headroom_ratio": 0,
    "retain_ratio": 0.2,
    "tool_result_max_bytes": 100,
    "summary_max_tokens": 200
  },
  "observability": {
    "enabled": true,
    "endpoint": "http://trace.test/api/public/otel",
    "public_key": "pk",
    "secret_key": "sk",
    "service_name": "egent-test",
    "capture_content": true,
    "sample_ratio": 0
  }
}`)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Dir != dir {
		t.Fatalf("Dir = %q, want %q", cfg.Dir, dir)
	}
	if cfg.File != filepath.Join(dir, ConfigFileName) {
		t.Fatalf("File = %q", cfg.File)
	}
	if cfg.TimeZone.Name != "UTC" {
		t.Fatalf("TimeZone.Name = %q, want UTC", cfg.TimeZone.Name)
	}
	if cfg.LLM.Provider != ProviderAnthropic {
		t.Fatalf("Provider = %q, want anthropic", cfg.LLM.Provider)
	}
	if cfg.LLM.Model != "claude-test" || cfg.LLM.APIKey != "file-key" {
		t.Fatalf("LLM = %#v", cfg.LLM)
	}
	if cfg.LLM.BaseURL != "https://example.test" {
		t.Fatalf("BaseURL = %q", cfg.LLM.BaseURL)
	}
	if !cfg.LLM.WebSearch {
		t.Fatal("WebSearch = false, want true")
	}
	if want := filepath.Join(home, "egent-test", "egent.db"); cfg.SQLite.Path != want {
		t.Fatalf("SQLite.Path = %q, want %q", cfg.SQLite.Path, want)
	}
	if cfg.Logging.Path != logPath {
		t.Fatalf("Logging.Path = %q, want %q", cfg.Logging.Path, logPath)
	}
	if cfg.Tools.WorkingDirectory != workDir {
		t.Fatalf("WorkingDirectory = %q, want %q", cfg.Tools.WorkingDirectory, workDir)
	}
	if cfg.Context.TriggerRatio != 0.5 ||
		cfg.Context.HeadroomRatio != 0 ||
		cfg.Context.RetainRatio != 0.2 ||
		cfg.Context.ToolResultMaxBytes != 100 ||
		cfg.Context.SummaryMaxTokens != 200 {
		t.Fatalf("Context = %#v", cfg.Context)
	}
	if !cfg.Observability.Enabled || !cfg.Observability.CaptureContent {
		t.Fatalf("Observability = %#v", cfg.Observability)
	}
	if cfg.Observability.SampleRatio != 0 {
		t.Fatalf("SampleRatio = %v, want 0", cfg.Observability.SampleRatio)
	}
	if cfg.Observability.Endpoint != "http://trace.test/api/public/otel" {
		t.Fatalf("Endpoint = %q", cfg.Observability.Endpoint)
	}
	if cfg.Observability.PublicKey != "pk" || cfg.Observability.SecretKey != "sk" {
		t.Fatalf(
			"trace keys = %q/%q",
			cfg.Observability.PublicKey,
			cfg.Observability.SecretKey,
		)
	}
}

// TestLoadEnvironmentOverridesConfigFile 验证环境变量优先于 config.json。
func TestLoadEnvironmentOverridesConfigFile(t *testing.T) {
	clearEgentEnvironment(t)
	dir := withConfigDir(t)
	writeConfigFile(t, dir, `{
  "timezone": "UTC",
  "llm": {
    "provider": "openai",
    "model": "file-model",
    "api_key": "file-key",
    "web_search": false
  },
  "storage": {
    "database": "file.db"
  },
  "context": {
    "trigger_ratio": 0.5
  }
}`)

	t.Setenv("EGENT_LLM_PROVIDER", "anthropic")
	t.Setenv("EGENT_LLM_MODEL", "env-model")
	t.Setenv("EGENT_LLM_API_KEY", "env-key")
	t.Setenv("EGENT_WEB_SEARCH_ENABLED", "true")
	t.Setenv("EGENT_SQLITE_PATH", "env.db")
	t.Setenv("EGENT_CONTEXT_TRIGGER_RATIO", "0.7")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.LLM.Provider != ProviderAnthropic {
		t.Fatalf("Provider = %q, want anthropic", cfg.LLM.Provider)
	}
	if cfg.LLM.Model != "env-model" || cfg.LLM.APIKey != "env-key" {
		t.Fatalf("LLM = %#v", cfg.LLM)
	}
	if !cfg.LLM.WebSearch {
		t.Fatal("WebSearch = false, want true from environment")
	}
	if cfg.SQLite.Path != "env.db" {
		t.Fatalf("SQLite.Path = %q, want env.db", cfg.SQLite.Path)
	}
	if cfg.Context.TriggerRatio != 0.7 {
		t.Fatalf("TriggerRatio = %v, want 0.7", cfg.Context.TriggerRatio)
	}
}

// TestLoadUsesConfigDirectoryDefaults 验证未配置存储路径时落在配置目录内。
func TestLoadUsesConfigDirectoryDefaults(t *testing.T) {
	clearEgentEnvironment(t)
	dir := withConfigDir(t)
	writeConfigFile(t, dir, `{"llm": {"model": "test-model", "api_key": "test-key"}}`)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if want := filepath.Join(dir, "egent.db"); cfg.SQLite.Path != want {
		t.Fatalf("SQLite.Path = %q, want %q", cfg.SQLite.Path, want)
	}
	if want := filepath.Join(dir, "log", "egent.log"); cfg.Logging.Path != want {
		t.Fatalf("Logging.Path = %q, want %q", cfg.Logging.Path, want)
	}
	if cfg.Tools.WorkingDirectory != "." {
		t.Fatalf("WorkingDirectory = %q, want .", cfg.Tools.WorkingDirectory)
	}
	wantWarnings := []int{100, 250, 450, 700, 1024}
	if !reflect.DeepEqual(cfg.Agent.StepBudgetWarnings, wantWarnings) {
		t.Fatalf(
			"StepBudgetWarnings = %v, want %v",
			cfg.Agent.StepBudgetWarnings,
			wantWarnings,
		)
	}
}

// TestLoadRejectsUnknownConfigKeys 验证拼写错误的配置项直接报错。
func TestLoadRejectsUnknownConfigKeys(t *testing.T) {
	clearEgentEnvironment(t)
	dir := withConfigDir(t)
	writeConfigFile(t, dir, `{
  "llm": {"model": "test-model", "api_key": "test-key", "api_kee": "typo"}
}`)

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "api_kee") {
		t.Fatalf("Load() error = %v, want unknown key error", err)
	}
}

// TestLoadRejectsInvalidFileValues 验证配置文件中的非法值被拒绝。
func TestLoadRejectsInvalidFileValues(t *testing.T) {
	cases := map[string]string{
		"provider":   `{"llm": {"provider": "other", "model": "m", "api_key": "k"}}`,
		"web_search": `{"llm": {"model": "m", "api_key": "k", "web_search": 1}}`,
		"trigger_ratio": `{"llm": {"model": "m", "api_key": "k"}, ` +
			`"context": {"trigger_ratio": 0}}`,
		"summary_max_tokens": `{"llm": {"model": "m", "api_key": "k"}, ` +
			`"context": {"summary_max_tokens": 0}}`,
		"sample_ratio": `{"llm": {"model": "m", "api_key": "k"}, ` +
			`"observability": {"sample_ratio": 2}}`,
		"trace_keys_must_pair": `{"llm": {"model": "m", "api_key": "k"}, ` +
			`"observability": {"public_key": "pk"}}`,
		"missing_model_and_key": `{"llm": {"model": ""}}`,
		"timezone_invalid_zone": `{"timezone": "Mars/Olympus", ` +
			`"llm": {"model": "m", "api_key": "k"}}`,
		"trailing_content": `{"llm": {"model": "m", "api_key": "k"}} {}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			clearEgentEnvironment(t)
			dir := withConfigDir(t)
			writeConfigFile(t, dir, content)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() error = nil for %s", name)
			}
		})
	}
}

// TestLoadDevModeUsesDotEnvOnly 验证含 EGENT_ 变量的 .env 只按开发模式读取。
func TestLoadDevModeUsesDotEnvOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	work := t.TempDir()
	t.Chdir(work)

	for _, name := range []string{"EGENT_LLM_MODEL", "EGENT_LLM_API_KEY"} {
		value, existed := os.LookupEnv(name)
		_ = os.Unsetenv(name)
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(name, value)
				return
			}
			_ = os.Unsetenv(name)
		})
	}
	if err := os.WriteFile(
		filepath.Join(work, ".env"),
		[]byte("EGENT_LLM_MODEL=dotenv-model\nEGENT_LLM_API_KEY=dotenv-key\n"),
		0o600,
	); err != nil {
		t.Fatalf("write .env error = %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.LLM.Model != "dotenv-model" || cfg.LLM.APIKey != "dotenv-key" {
		t.Fatalf("LLM = %#v, want values from .env", cfg.LLM)
	}
	configPath := filepath.Join(home, defaultConfigDirName, ConfigFileName)
	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config file = %v, want not created in dev mode", err)
	}
}

// TestLoadCreatesConfigFileWhenMissing 验证新用户首次加载会自动创建模板且不覆盖已有文件。
func TestLoadCreatesConfigFileWhenMissing(t *testing.T) {
	clearEgentEnvironment(t)
	dir := withConfigDir(t)
	t.Setenv("EGENT_LLM_MODEL", "test-model")
	t.Setenv("EGENT_LLM_API_KEY", "test-key")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	path := filepath.Join(dir, ConfigFileName)
	if cfg.File != path {
		t.Fatalf("File = %q, want %q", cfg.File, path)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config file was not created: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %v, want 0600", mode)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config error = %v", err)
	}
	var decoded map[string]any
	// 模板带有 // 行注释，先按加载路径剥掉注释再校验结构。
	if err := json.Unmarshal(stripJSONComments(content), &decoded); err != nil {
		t.Fatalf("template is not valid JSON: %v", err)
	}

	// 已有文件里的用户配置在后续启动中不能被模板覆盖。
	t.Setenv("EGENT_LLM_MODEL", "")
	t.Setenv("EGENT_LLM_API_KEY", "")
	if err := os.WriteFile(
		path,
		[]byte(`{"llm": {"model": "custom-model", "api_key": "custom-key"}}`),
		0o600,
	); err != nil {
		t.Fatalf("rewrite config error = %v", err)
	}

	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() after edit error = %v", err)
	}
	if cfg.LLM.Model != "custom-model" || cfg.LLM.APIKey != "custom-key" {
		t.Fatalf("LLM = %#v, want custom values preserved", cfg.LLM)
	}
}

// TestEnsureFileReportsCreation 验证 EnsureFile 只在首次创建时报告新建。
func TestEnsureFileReportsCreation(t *testing.T) {
	clearEgentEnvironment(t)
	dir := withConfigDir(t)

	path, created, err := EnsureFile()
	if err != nil {
		t.Fatalf("EnsureFile() error = %v", err)
	}
	if !created {
		t.Fatal("created = false, want true on first call")
	}
	if path != filepath.Join(dir, ConfigFileName) {
		t.Fatalf("path = %q", path)
	}

	if _, created, err = EnsureFile(); err != nil {
		t.Fatalf("EnsureFile() second error = %v", err)
	}
	if created {
		t.Fatal("created = true on second call, want false")
	}
}

// TestInitFileWritesTemplate 验证初始化写入模板、拒绝覆盖并保持文件权限。
func TestInitFileWritesTemplate(t *testing.T) {
	clearEgentEnvironment(t)
	dir := withConfigDir(t)

	path, err := InitFile(false)
	if err != nil {
		t.Fatalf("InitFile() error = %v", err)
	}
	if path != filepath.Join(dir, ConfigFileName) {
		t.Fatalf("InitFile() path = %q", path)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %v, want 0600", mode)
	}

	if _, err := InitFile(false); err == nil {
		t.Fatal("InitFile() overwrite error = nil, want exists error")
	}
	if _, err := InitFile(true); err != nil {
		t.Fatalf("InitFile(force) error = %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config error = %v", err)
	}
	var decoded map[string]any
	// 模板带有 // 行注释，先按加载路径剥掉注释再校验结构。
	if err := json.Unmarshal(stripJSONComments(content), &decoded); err != nil {
		t.Fatalf("template is not valid JSON: %v", err)
	}
	for _, key := range []string{
		"timezone", "llm", "storage", "tools", "agent", "context",
		"observability",
	} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("template missing key %q", key)
		}
	}
	_, err = Load()
	if err == nil {
		t.Fatal("Load() after init error = nil, want a guidance error")
	}
	// 空模板要一次说清缺哪项、改哪个文件，这是安装后唯一的引导。
	for _, want := range []string{path, "llm.api_key", "EGENT_LLM_API_KEY"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("Load() error = %q, want it to mention %q", err, want)
		}
	}
}

// TestExpandUserPath 验证 ~ 前缀展开为 home 目录。
func TestExpandUserPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir() error = %v", err)
	}
	cases := map[string]string{
		"~":               home,
		"~/egent/data.db": filepath.Join(home, "egent", "data.db"),
		"/tmp/egent.db":   "/tmp/egent.db",
		"relative.db":     "relative.db",
	}
	for input, want := range cases {
		if got := expandUserPath(input); got != want {
			t.Fatalf("expandUserPath(%q) = %q, want %q", input, got, want)
		}
	}
}

// TestDefaultTemplateExplainsOptionalModel 验证模板用注释说明模型名可以留空。
func TestDefaultTemplateExplainsOptionalModel(t *testing.T) {
	template := DefaultTemplate()
	if !strings.Contains(template, configModelHint) {
		t.Fatalf("template = %q, want the model hint", template)
	}
	if strings.Contains(template, `"model"`) {
		t.Fatalf("template = %q, want no model field", template)
	}
}

// TestLoadAcceptsLineComments 验证配置文件里的 // 行注释会被忽略，
// 字符串内部的 // 不受影响。
func TestLoadAcceptsLineComments(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	configPath := filepath.Join(t.TempDir(), "config.json")
	content := `{
  // 顶部说明
  "llm": {
    // 模型名留空时自动选择
    "provider": "openai",
    "base_url": "https://example.com/v1", // 行尾注释
    "api_key": "sk-test"
  }
}
`
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	settings, err := loadFileSettings(configPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if settings.LLM.Provider == nil || *settings.LLM.Provider != "openai" {
		t.Fatalf("provider = %v, want openai", settings.LLM.Provider)
	}
	if settings.LLM.BaseURL == nil || *settings.LLM.BaseURL != "https://example.com/v1" {
		t.Fatalf("base url = %v, want the address with // intact", settings.LLM.BaseURL)
	}
	if settings.LLM.APIKey == nil || *settings.LLM.APIKey != "sk-test" {
		t.Fatalf("api key = %v, want sk-test", settings.LLM.APIKey)
	}
}
