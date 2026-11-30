package config

import "testing"

// TestLoadContextConfigDefaults 验证上下文配置未设置时使用默认值。
func TestLoadContextConfigDefaults(t *testing.T) {
	clearContextEnvironment(t)

	got, err := loadContextConfig(fileContextSettings{})
	if err != nil {
		t.Fatalf("loadContextConfig(fileContextSettings{}) error = %v", err)
	}
	if got.TriggerRatio != 0.80 {
		t.Fatalf("TriggerRatio = %v, want 0.80", got.TriggerRatio)
	}
	if got.HeadroomRatio != 0.05 {
		t.Fatalf("HeadroomRatio = %v, want 0.05", got.HeadroomRatio)
	}
	if got.RetainRatio != 0.16 {
		t.Fatalf("RetainRatio = %v, want 0.16", got.RetainRatio)
	}
	if got.ToolResultMaxBytes != 16*1024 {
		t.Fatalf(
			"ToolResultMaxBytes = %d, want %d",
			got.ToolResultMaxBytes,
			16*1024,
		)
	}
	if got.SummaryMaxTokens != 64*1024 {
		t.Fatalf(
			"SummaryMaxTokens = %d, want %d",
			got.SummaryMaxTokens,
			64*1024,
		)
	}
}

// TestLoadContextConfigOverrides 验证环境变量可以覆盖上下文默认值。
func TestLoadContextConfigOverrides(t *testing.T) {
	clearContextEnvironment(t)
	t.Setenv("EGENT_CONTEXT_TRIGGER_RATIO", "0.7")
	t.Setenv("EGENT_CONTEXT_HEADROOM_RATIO", "0.03")
	t.Setenv("EGENT_CONTEXT_RETAIN_RATIO", "0.2")
	t.Setenv("EGENT_TOOL_RESULT_MAX_BYTES", "8192")
	t.Setenv("EGENT_CONTEXT_SUMMARY_MAX_TOKENS", "32768")

	got, err := loadContextConfig(fileContextSettings{})
	if err != nil {
		t.Fatalf("loadContextConfig(fileContextSettings{}) error = %v", err)
	}
	if got.TriggerRatio != 0.7 {
		t.Fatalf("TriggerRatio = %v, want 0.7", got.TriggerRatio)
	}
	if got.HeadroomRatio != 0.03 {
		t.Fatalf("HeadroomRatio = %v, want 0.03", got.HeadroomRatio)
	}
	if got.RetainRatio != 0.2 {
		t.Fatalf("RetainRatio = %v, want 0.2", got.RetainRatio)
	}
	if got.ToolResultMaxBytes != 8192 {
		t.Fatalf("ToolResultMaxBytes = %d, want 8192", got.ToolResultMaxBytes)
	}
	if got.SummaryMaxTokens != 32768 {
		t.Fatalf("SummaryMaxTokens = %d, want 32768", got.SummaryMaxTokens)
	}
}

// TestLoadContextConfigRejectsInvalidValues 验证非法上下文配置会返回错误。
func TestLoadContextConfigRejectsInvalidValues(t *testing.T) {
	cases := map[string]string{
		"EGENT_CONTEXT_TRIGGER_RATIO":      "0",
		"EGENT_CONTEXT_HEADROOM_RATIO":     "1",
		"EGENT_CONTEXT_RETAIN_RATIO":       "-0.1",
		"EGENT_TOOL_RESULT_MAX_BYTES":      "0",
		"EGENT_CONTEXT_SUMMARY_MAX_TOKENS": "0",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			clearContextEnvironment(t)
			t.Setenv(name, value)
			if _, err := loadContextConfig(fileContextSettings{}); err == nil {
				t.Fatalf("loadContextConfig(fileContextSettings{}) error = nil for %s=%s", name, value)
			}
		})
	}
}

// clearContextEnvironment 清理测试涉及的上下文环境变量。
func clearContextEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"EGENT_CONTEXT_TRIGGER_RATIO",
		"EGENT_CONTEXT_HEADROOM_RATIO",
		"EGENT_CONTEXT_RETAIN_RATIO",
		"EGENT_TOOL_RESULT_MAX_BYTES",
		"EGENT_CONTEXT_SUMMARY_MAX_TOKENS",
	} {
		t.Setenv(name, "")
	}
}
