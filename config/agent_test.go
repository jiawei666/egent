package config

import (
	"reflect"
	"testing"
)

// TestLoadAgentConfigDefaults 验证未设置时使用内置步数提醒阈值。
func TestLoadAgentConfigDefaults(t *testing.T) {
	clearAgentEnvironment(t)

	got, err := loadAgentConfig(fileAgentSettings{})
	if err != nil {
		t.Fatalf("loadAgentConfig(fileAgentSettings{}) error = %v", err)
	}
	want := []int{100, 250, 450, 700, 1024}
	if !reflect.DeepEqual(got.StepBudgetWarnings, want) {
		t.Fatalf("StepBudgetWarnings = %v, want %v", got.StepBudgetWarnings, want)
	}
}

// TestLoadAgentConfigOverrides 验证环境变量和配置文件都能覆盖步数提醒阈值。
func TestLoadAgentConfigOverrides(t *testing.T) {
	clearAgentEnvironment(t)
	t.Setenv("EGENT_AGENT_STEP_BUDGET_WARNINGS", "50, 120 ,300")

	got, err := loadAgentConfig(fileAgentSettings{})
	if err != nil {
		t.Fatalf("loadAgentConfig() error = %v", err)
	}
	if want := []int{50, 120, 300}; !reflect.DeepEqual(got.StepBudgetWarnings, want) {
		t.Fatalf("StepBudgetWarnings = %v, want %v", got.StepBudgetWarnings, want)
	}

	clearAgentEnvironment(t)
	fileValue := []int{20, 40}
	got, err = loadAgentConfig(fileAgentSettings{StepBudgetWarnings: &fileValue})
	if err != nil {
		t.Fatalf("loadAgentConfig() error = %v", err)
	}
	if want := []int{20, 40}; !reflect.DeepEqual(got.StepBudgetWarnings, want) {
		t.Fatalf("StepBudgetWarnings = %v, want %v", got.StepBudgetWarnings, want)
	}
}

// TestLoadAgentConfigRejectsInvalidValues 验证非法步数提醒配置直接报错。
func TestLoadAgentConfigRejectsInvalidValues(t *testing.T) {
	cases := map[string]string{
		"非整数":   "100,abc",
		"单值太小":  "1,10",
		"未严格递增": "100,100",
		"降序":    "300,100",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			clearAgentEnvironment(t)
			t.Setenv("EGENT_AGENT_STEP_BUDGET_WARNINGS", raw)
			if _, err := loadAgentConfig(fileAgentSettings{}); err == nil {
				t.Fatalf("loadAgentConfig() error = nil, want error for %q", raw)
			}
		})
	}
}

// clearAgentEnvironment 清理测试涉及的步数预算环境变量。
func clearAgentEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"EGENT_AGENT_STEP_BUDGET_WARNINGS",
	} {
		t.Setenv(name, "")
	}
}
