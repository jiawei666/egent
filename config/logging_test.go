package config

import "testing"

// TestLoadLoggingConfigDefaults 验证未配置时使用默认日志文件。
func TestLoadLoggingConfigDefaults(t *testing.T) {
	t.Setenv("EGENT_LOG_PATH", "")

	got := loadLoggingConfig()
	if got.Path != "./log/egent.log" {
		t.Fatalf("Path = %q, want ./log/egent.log", got.Path)
	}
}

// TestLoadLoggingConfigOverrides 验证环境变量可以覆盖日志文件路径。
func TestLoadLoggingConfigOverrides(t *testing.T) {
	t.Setenv("EGENT_LOG_PATH", "/tmp/egent-debug.log")

	got := loadLoggingConfig()
	if got.Path != "/tmp/egent-debug.log" {
		t.Fatalf("Path = %q, want /tmp/egent-debug.log", got.Path)
	}
}
