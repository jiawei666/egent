package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadLoggingConfigResolution 验证日志路径的三层来源与优先级。
//
// 三层是同一个字段的三种来源，优先级是这条链的核心：环境变量最高、配置文件
// 其次、调用方传入的默认值兜底。拆成三个测试时，「谁优先」只能写在注释里，
// 没有任何一个用例同时看到两个来源。
func TestLoadLoggingConfigResolution(t *testing.T) {
	// 一层：没有任何来源时用调用方传入的默认值。
	t.Setenv("EGENT_LOG_PATH", "")
	if got := loadLoggingConfig(nil, "./log/egent.log"); got.Path != "./log/egent.log" {
		t.Fatalf("Path = %q, want ./log/egent.log", got.Path)
	}

	// 二层：环境变量覆盖默认值。
	t.Setenv("EGENT_LOG_PATH", "/tmp/egent-debug.log")
	if got := loadLoggingConfig(nil, "./log/egent.log"); got.Path != "/tmp/egent-debug.log" {
		t.Fatalf("Path = %q, want /tmp/egent-debug.log", got.Path)
	}

	// 三层：环境变量优先级高于配置文件值——这一条才是「优先级」本身。
	fileValue := "~/egent-custom.log"
	if got := loadLoggingConfig(&fileValue, "./log/egent.log"); got.Path != "/tmp/egent-debug.log" {
		t.Fatalf("Path = %q, want the environment value to win", got.Path)
	}

	// 四层：没有环境变量时配置文件值生效，并把 ~ 展开成绝对路径。
	t.Setenv("EGENT_LOG_PATH", "")
	got := loadLoggingConfig(&fileValue, "./log/egent.log")
	if !filepath.IsAbs(got.Path) || !strings.HasSuffix(got.Path, "egent-custom.log") {
		t.Fatalf("Path = %q, want expanded home path", got.Path)
	}
}
