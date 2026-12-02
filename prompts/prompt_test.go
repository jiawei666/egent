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

// TestBuildSystemPromptDescribesSupportedTools 验证系统指令只描述已支持的工具，
// 不会提及已移除的计划工具。
func TestBuildSystemPromptDescribesSupportedTools(t *testing.T) {
	systemPrompt, err := BuildSystemPrompt()
	if err != nil {
		t.Fatalf("BuildSystemPrompt() error = %v", err)
	}
	for _, unsupported := range []string{
		"update_plan",
		"apply_patch",
		"Plan Mode",
		"approval",
		"sandbox",
		"read_image",
	} {
		if strings.Contains(systemPrompt, unsupported) {
			t.Fatalf("system prompt contains unsupported feature %q", unsupported)
		}
	}
	if !strings.Contains(systemPrompt, "## Tool use") {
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

// TestBuildRuntimeContextIncludesSkillsCatalog 验证技能清单注入运行时上下文，
// 并排在 AGENTS.md 说明之前。
func TestBuildRuntimeContextIncludesSkillsCatalog(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create repository marker: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "AGENTS.md"),
		[]byte("Repository rules."),
		0o644,
	); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	catalog := "## Skills\n\n- `release`: Publish the project.\n"
	context, err := BuildRuntimeContext(RuntimeOptions{
		WorkingDirectory: root,
		Shell:            "bash",
		StartedAt:        time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		SkillsCatalog:    catalog,
	})
	if err != nil {
		t.Fatalf("BuildRuntimeContext() error = %v", err)
	}
	if !strings.Contains(context, catalog) {
		t.Fatalf("runtime context is missing the skills catalog:\n%s", context)
	}
	skillsIndex := strings.Index(context, "## Skills")
	instructionsIndex := strings.Index(context, "## AGENTS.md instructions")
	if skillsIndex < 0 || instructionsIndex < 0 || skillsIndex > instructionsIndex {
		t.Fatalf("skills catalog must precede AGENTS.md:\n%s", context)
	}
}

// TestBuildRuntimeContextOmitsEmptySkillsCatalog 验证没有技能时不插入空小节。
func TestBuildRuntimeContextOmitsEmptySkillsCatalog(t *testing.T) {
	root := t.TempDir()
	context, err := BuildRuntimeContext(RuntimeOptions{
		WorkingDirectory: root,
		StartedAt:        time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("BuildRuntimeContext() error = %v", err)
	}
	if strings.Contains(context, "## Skills") {
		t.Fatalf("runtime context must not contain an empty skills section:\n%s", context)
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

// TestBuildSubagentInstruction 验证子代理指令保留基础提示词并追加职责说明。
func TestBuildSubagentInstruction(t *testing.T) {
	base := "base instruction\n"
	got := BuildSubagentInstruction(base)
	if !strings.HasPrefix(got, "base instruction") {
		t.Fatalf("subagent instruction = %q, want base prefix", got)
	}
	if !strings.Contains(got, "You are a subagent started by the main agent") {
		t.Fatalf("subagent instruction = %q, want subagent notice", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Fatalf("subagent instruction = %q, want trailing newline", got)
	}
	if !strings.Contains(got, "send_message") {
		t.Fatalf("subagent instruction = %q, want parent messaging guidance", got)
	}
	if strings.Count(got, "\n\n") != 2 {
		t.Fatalf("subagent instruction = %q, want two paragraphs", got)
	}
}

// TestBuildSubagentInstructionTrimsBaseNewline 验证基础提示词末尾换行不会重复。
func TestBuildSubagentInstructionTrimsBaseNewline(t *testing.T) {
	got := BuildSubagentInstruction("base\n\n")
	if !strings.HasPrefix(got, "base\n\n") {
		t.Fatalf("subagent instruction = %q, want trimmed base", got)
	}
}
