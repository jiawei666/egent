package config

import "testing"

// TestLoadContextConfigResolution 验证上下文预算的三层来源：默认值、环境变量
// 覆盖、非法值拒绝。
//
// 五个预算字段永远一起生效，拆成三个测试会让四十二行断言各写一遍；一条链按
// 「同一组字段的三种来源」推进，断言集中在一个比对函数里，新增字段时也只改
// 一处。
func TestLoadContextConfigResolution(t *testing.T) {
	// 一层：未配置时取默认值。
	clearContextEnvironment(t)
	got, err := loadContextConfig(fileContextSettings{})
	if err != nil {
		t.Fatalf("loadContextConfig(fileContextSettings{}) error = %v", err)
	}
	assertContextBudget(t, got, Context{
		TriggerRatio:       0.80,
		HeadroomRatio:      0.05,
		RetainRatio:        0.16,
		ToolResultMaxBytes: 16 * 1024,
		SummaryMaxTokens:   64 * 1024,
	})

	// 二层：环境变量整体覆盖，字段之间互不干扰。
	clearContextEnvironment(t)
	t.Setenv("EGENT_CONTEXT_TRIGGER_RATIO", "0.7")
	t.Setenv("EGENT_CONTEXT_HEADROOM_RATIO", "0.03")
	t.Setenv("EGENT_CONTEXT_RETAIN_RATIO", "0.2")
	t.Setenv("EGENT_TOOL_RESULT_MAX_BYTES", "8192")
	t.Setenv("EGENT_CONTEXT_SUMMARY_MAX_TOKENS", "32768")
	got, err = loadContextConfig(fileContextSettings{})
	if err != nil {
		t.Fatalf("loadContextConfig(fileContextSettings{}) error = %v", err)
	}
	assertContextBudget(t, got, Context{
		TriggerRatio:       0.7,
		HeadroomRatio:      0.03,
		RetainRatio:        0.2,
		ToolResultMaxBytes: 8192,
		SummaryMaxTokens:   32768,
	})

	// 三层：任一字段越界都要报错，不能被其他字段的合法值掩盖。
	for name, value := range map[string]string{
		"EGENT_CONTEXT_TRIGGER_RATIO":      "0",
		"EGENT_CONTEXT_HEADROOM_RATIO":     "1",
		"EGENT_CONTEXT_RETAIN_RATIO":       "-0.1",
		"EGENT_TOOL_RESULT_MAX_BYTES":      "0",
		"EGENT_CONTEXT_SUMMARY_MAX_TOKENS": "0",
	} {
		t.Run(name, func(t *testing.T) {
			clearContextEnvironment(t)
			t.Setenv(name, value)
			if _, err := loadContextConfig(fileContextSettings{}); err == nil {
				t.Fatalf("loadContextConfig(fileContextSettings{}) error = nil for %s=%s", name, value)
			}
		})
	}
}

// assertContextBudget 逐字段比对上下文预算，失败信息带上字段名。
func assertContextBudget(t *testing.T, got Context, want Context) {
	t.Helper()
	if got.TriggerRatio != want.TriggerRatio {
		t.Fatalf("TriggerRatio = %v, want %v", got.TriggerRatio, want.TriggerRatio)
	}
	if got.HeadroomRatio != want.HeadroomRatio {
		t.Fatalf("HeadroomRatio = %v, want %v", got.HeadroomRatio, want.HeadroomRatio)
	}
	if got.RetainRatio != want.RetainRatio {
		t.Fatalf("RetainRatio = %v, want %v", got.RetainRatio, want.RetainRatio)
	}
	if got.ToolResultMaxBytes != want.ToolResultMaxBytes {
		t.Fatalf("ToolResultMaxBytes = %d, want %d", got.ToolResultMaxBytes, want.ToolResultMaxBytes)
	}
	if got.SummaryMaxTokens != want.SummaryMaxTokens {
		t.Fatalf("SummaryMaxTokens = %d, want %d", got.SummaryMaxTokens, want.SummaryMaxTokens)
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
