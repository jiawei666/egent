package prompts

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestBuildSystemPromptIncludesPlanOnlyWhenEnabled 验证计划说明只在工具可用时注入。
func TestBuildSystemPromptIncludesPlanOnlyWhenEnabled(t *testing.T) {
	withPlan, err := BuildSystemPrompt(SystemOptions{UpdatePlan: true})
	if err != nil {
		t.Fatalf("BuildSystemPrompt() error = %v", err)
	}
	if !strings.Contains(withPlan, "`update_plan`") {
		t.Fatal("system prompt does not describe update_plan")
	}
	for _, unsupported := range []string{
		"apply_patch",
		"Plan Mode",
		"approval",
		"sandbox",
		"read_image",
		"MCP",
		"Skill",
	} {
		if strings.Contains(withPlan, unsupported) {
			t.Fatalf("system prompt contains unsupported feature %q", unsupported)
		}
	}

	withoutPlan, err := BuildSystemPrompt(SystemOptions{})
	if err != nil {
		t.Fatalf("BuildSystemPrompt() without plan error = %v", err)
	}
	if strings.Contains(withoutPlan, "update_plan") {
		t.Fatal("system prompt mentions update_plan while the tool is unavailable")
	}
	if !strings.Contains(withoutPlan, "## Tool use") {
		t.Fatal("system prompt lost the stable tool guidance")
	}
}

// TestBuildRuntimeContextIncludesOrderedAgentInstructions 验证运行时上下文包含宿主环境
// 和从仓库根目录到当前目录的 AGENTS.md。
func TestBuildRuntimeContextIncludesOrderedAgentInstructions(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create .git: %v", err)
	}
	service := filepath.Join(root, "service")
	workingDirectory := filepath.Join(service, "pkg")
	if err := os.MkdirAll(workingDirectory, 0o755); err != nil {
		t.Fatalf("create working directory: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "AGENTS.md"),
		[]byte("root rule"),
		0o644,
	); err != nil {
		t.Fatalf("write root AGENTS.md: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(service, "AGENTS.md"),
		[]byte("service rule"),
		0o644,
	); err != nil {
		t.Fatalf("write service AGENTS.md: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(workingDirectory, "AGENTS.md"),
		[]byte("package rule"),
		0o644,
	); err != nil {
		t.Fatalf("write package AGENTS.md: %v", err)
	}

	startedAt := time.Date(
		2026,
		time.November,
		30,
		12,
		34,
		56,
		0,
		time.FixedZone("CST", 8*60*60),
	)
	context, err := BuildRuntimeContext(RuntimeOptions{
		WorkingDirectory: workingDirectory,
		Shell:            "bash",
		StartedAt:        startedAt,
	})
	if err != nil {
		t.Fatalf("BuildRuntimeContext() error = %v", err)
	}

	expected := []string{
		"# Runtime context",
		"Working directory: `" + workingDirectory + "`",
		"Operating system: `" + goruntime.GOOS + "`",
		"CPU architecture: `" + goruntime.GOARCH + "`",
		"Shell: `bash`",
		"2026-11-30 12:34:56",
		"CST",
		"UTC+08:00",
		"Git repository root: `" + root + "`",
		"## AGENTS.md instructions",
	}
	for _, value := range expected {
		if !strings.Contains(context, value) {
			t.Fatalf("runtime context does not contain %q:\n%s", value, context)
		}
	}

	rootIndex := strings.Index(context, "root rule")
	serviceIndex := strings.Index(context, "service rule")
	packageIndex := strings.Index(context, "package rule")
	if rootIndex < 0 || serviceIndex <= rootIndex || packageIndex <= serviceIndex {
		t.Fatalf(
			"AGENTS.md order root/service/package = %d/%d/%d",
			rootIndex,
			serviceIndex,
			packageIndex,
		)
	}
}

// TestBuildRuntimeContextTruncatesLargeAgentInstructions 验证超大 AGENTS.md 会按
// 字节上限截断且保持 UTF-8。
func TestBuildRuntimeContextTruncatesLargeAgentInstructions(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create .git: %v", err)
	}
	content := strings.Repeat("界", maxAgentInstructionsBytes)
	if err := os.WriteFile(
		filepath.Join(root, "AGENTS.md"),
		[]byte(content),
		0o644,
	); err != nil {
		t.Fatalf("write large AGENTS.md: %v", err)
	}

	context, err := BuildRuntimeContext(RuntimeOptions{
		WorkingDirectory: root,
		StartedAt:        time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("BuildRuntimeContext() error = %v", err)
	}
	if !strings.Contains(context, "[Content truncated because of the size limit]") {
		t.Fatal("runtime context does not report AGENTS.md truncation")
	}
	if !utf8.ValidString(context) {
		t.Fatal("runtime context is not valid UTF-8")
	}
}
