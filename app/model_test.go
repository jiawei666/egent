package app

import (
	"path/filepath"
	"testing"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
)

// TestResolveStartupModelPrecedence 验证启动模型的优先级顺序。
func TestResolveStartupModelPrecedence(t *testing.T) {
	available := []string{"list-first", "list-second"}

	cases := []struct {
		name     string
		settings config.LLM
		recorded string
		want     string
	}{
		{
			name:     "环境变量优先于记录和列表",
			settings: config.LLM{Model: "from-env", ModelFromEnv: true},
			recorded: "from-state",
			want:     "from-env",
		},
		{
			name:     "本机记录优先于配置文件和列表",
			settings: config.LLM{Model: "from-file"},
			recorded: "from-state",
			want:     "from-state",
		},
		{
			name:     "配置文件模型优先于列表",
			settings: config.LLM{Model: "from-file"},
			want:     "from-file",
		},
		{
			name: "列表第一个作为兜底",
			want: "list-first",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := resolveStartupModel(testCase.settings, testCase.recorded, available)
			if err != nil {
				t.Fatalf("resolveStartupModel() error = %v", err)
			}
			if got != testCase.want {
				t.Fatalf("model = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestResolveStartupModelWithoutCandidates 验证既无记录也无列表时给出引导错误。
func TestResolveStartupModelWithoutCandidates(t *testing.T) {
	_, err := resolveStartupModel(config.LLM{}, "", nil)
	if err == nil {
		t.Fatal("resolveStartupModel() error = nil, want guidance")
	}
}

// TestAgentModelFollowsSelectionAndSubagentOverride 验证子 Agent 模型的使用规则。
func TestAgentModelFollowsSelectionAndSubagentOverride(t *testing.T) {
	application := &Application{
		cfg: config.Config{LLM: config.LLM{MaxTokens: 4096}},
		models: &modelChoice{
			name:   "main-model",
			limits: domain.ModelLimits{ContextWindow: 200_000, MaxOutputTokens: 4096},
			available: []string{
				"main-model",
			},
		},
	}

	name, limits := application.agentModel(agentSpec{})
	if name != "main-model" {
		t.Fatalf("main model = %q, want main-model", name)
	}
	if limits.ContextWindow != 200_000 {
		t.Fatalf("main window = %d, want 200000", limits.ContextWindow)
	}

	subName, subLimits := application.agentModel(agentSpec{subagent: true})
	if subName != "main-model" {
		t.Fatalf("subagent model = %q, want to follow main-model", subName)
	}
	if subLimits != limits {
		t.Fatalf("subagent limits = %v, want %v", subLimits, limits)
	}

	application.cfg.LLM.SubagentModel = "gpt-5-mini"
	subName, subLimits = application.agentModel(agentSpec{subagent: true})
	if subName != "gpt-5-mini" {
		t.Fatalf("subagent model = %q, want gpt-5-mini", subName)
	}
	if subLimits.ContextWindow <= 0 || subLimits.MaxOutputTokens != 4096 {
		t.Fatalf("subagent limits = %v, want a resolved window and configured output cap", subLimits)
	}
}

// TestSetModelSwitchesAndPersists 验证切换模型会更新选择并写入本机记录。
func TestSetModelSwitchesAndPersists(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	application := &Application{
		cfg:    config.Config{LLM: config.LLM{MaxTokens: 4096}},
		models: &modelChoice{name: "old-model"},
	}

	if err := application.SetModel("gpt-5-codex"); err != nil {
		t.Fatalf("SetModel() error = %v", err)
	}
	if got := application.CurrentModel(); got != "gpt-5-codex" {
		t.Fatalf("CurrentModel() = %q, want gpt-5-codex", got)
	}
	if got := application.CurrentContextWindow(); got <= 0 {
		t.Fatalf("CurrentContextWindow() = %d, want positive", got)
	}

	state, err := config.LoadState()
	if err != nil {
		t.Fatalf("LoadState() error = %v", err)
	}
	if state.Model != "gpt-5-codex" {
		t.Fatalf("persisted model = %q, want gpt-5-codex", state.Model)
	}
	if path, err := config.StateFile(); err != nil ||
		path != filepath.Join(home, ".egent", "state.json") {
		t.Fatalf("StateFile() = %q, %v", path, err)
	}
}

// TestSetModelRejectsEmptyName 验证空模型名不会被当成有效切换。
func TestSetModelRejectsEmptyName(t *testing.T) {
	application := &Application{
		cfg:    config.Config{LLM: config.LLM{MaxTokens: 4096}},
		models: &modelChoice{name: "old-model"},
	}

	if err := application.SetModel("  "); err == nil {
		t.Fatal("SetModel() error = nil, want a validation error")
	}
	if got := application.CurrentModel(); got != "old-model" {
		t.Fatalf("CurrentModel() = %q, want old-model unchanged", got)
	}
}

// TestLimitsPreferGatewayWindow 验证网关上报的窗口优先于内置模型表。
func TestLimitsPreferGatewayWindow(t *testing.T) {
	t.Parallel()

	application := &Application{
		cfg: config.Config{LLM: config.LLM{MaxTokens: 32_000}},
		models: &modelChoice{
			name:    "auto/gpt-6-luna",
			windows: map[string]int{"auto/gpt-6-luna": 262_144},
		},
	}

	limits, source := application.limitsWithSource("auto/gpt-6-luna")
	if limits.ContextWindow != 262_144 {
		t.Fatalf("ContextWindow = %d, want the gateway value 262144", limits.ContextWindow)
	}
	if source != "gateway" {
		t.Fatalf("source = %q, want gateway", source)
	}
	if limits.MaxOutputTokens != 32_000 {
		t.Fatalf("MaxOutputTokens = %d, want the configured 32000", limits.MaxOutputTokens)
	}
}

// TestLimitsFallBackToCatalog 验证网关没有上报时回退到内置模型表。
func TestLimitsFallBackToCatalog(t *testing.T) {
	t.Parallel()

	application := &Application{
		cfg:    config.Config{LLM: config.LLM{MaxTokens: 32_000}},
		models: &modelChoice{windows: map[string]int{"other-model": 1_000}},
	}

	limits, source := application.limitsWithSource("workbuddy/deepseek-v4.1-flash")
	if source != "catalog" {
		t.Fatalf("source = %q, want catalog", source)
	}
	if want := config.ContextWindowFor("workbuddy/deepseek-v4.1-flash"); limits.ContextWindow != want {
		t.Fatalf("ContextWindow = %d, want %d from the builtin table", limits.ContextWindow, want)
	}
}
