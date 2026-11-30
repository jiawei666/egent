package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadLoggingConfigDefaults 验证未配置时使用传入的默认日志文件。
func TestLoadLoggingConfigDefaults(t *testing.T) {
	t.Setenv("EGENT_LOG_PATH", "")

	got := loadLoggingConfig(nil, "./log/egent.log")
	if got.Path != "./log/egent.log" {
		t.Fatalf("Path = %q, want ./log/egent.log", got.Path)
	}
}

// TestLoadLoggingConfigOverrides 验证环境变量可以覆盖日志文件路径。
func TestLoadLoggingConfigOverrides(t *testing.T) {
	t.Setenv("EGENT_LOG_PATH", "/tmp/egent-debug.log")

	got := loadLoggingConfig(nil, "./log/egent.log")
	if got.Path != "/tmp/egent-debug.log" {
		t.Fatalf("Path = %q, want /tmp/egent-debug.log", got.Path)
	}
}

// TestLoadLoggingConfigUsesFileValue 验证配置文件中的日志路径生效。
func TestLoadLoggingConfigUsesFileValue(t *testing.T) {
	t.Setenv("EGENT_LOG_PATH", "")
	fileValue := "~/egent-custom.log"

	got := loadLoggingConfig(&fileValue, "./log/egent.log")
	if !filepath.IsAbs(got.Path) || !strings.HasSuffix(got.Path, "egent-custom.log") {
		t.Fatalf("Path = %q, want expanded home path", got.Path)
	}
}
