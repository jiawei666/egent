package prompts

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
)

// TestBuildSystemPromptDescribesSupportedTools 验证系统指令只描述已支持的工具，
// 不会提及已移除的计划工具。
func TestBuildSystemPromptDescribesSupportedTools(t *testing.T) {
	systemPrompt, err := BuildSystemPrompt(SystemPromptOptions{})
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
		"`find`",
		"`ls`",
	} {
		if strings.Contains(systemPrompt, unsupported) {
			t.Fatalf("system prompt contains unsupported feature %q", unsupported)
		}
	}
	if !strings.Contains(systemPrompt, "## Tool use") {
		t.Fatal("system prompt lost the stable tool guidance")
	}
}

// TestBuildSystemPromptGatesGoalSection 验证 goal 章节只出现在具备 goal 工具的 Agent 中。
func TestBuildSystemPromptGatesGoalSection(t *testing.T) {
	withoutGoals, err := BuildSystemPrompt(SystemPromptOptions{})
	if err != nil {
		t.Fatalf("BuildSystemPrompt() error = %v", err)
	}
	if strings.Contains(withoutGoals, "## Goals") {
		t.Fatalf("subagent prompt must not mention goals:\n%s", withoutGoals)
	}

	withGoals, err := BuildSystemPrompt(SystemPromptOptions{Goals: true})
	if err != nil {
		t.Fatalf("BuildSystemPrompt(Goals) error = %v", err)
	}
	for _, want := range []string{
		"## Goals",
		"`create_goal`",
		"`<goal_turn>`",
		"`update_goal`",
	} {
		if !strings.Contains(withGoals, want) {
			t.Fatalf("main agent prompt is missing %q:\n%s", want, withGoals)
		}
	}
}

// TestBuildSystemPromptGatesPlanSection 验证清单章节只出现在具备 todo_write 的 Agent 中。
func TestBuildSystemPromptGatesPlanSection(t *testing.T) {
	withoutPlan, err := BuildSystemPrompt(SystemPromptOptions{Goals: true})
	if err != nil {
		t.Fatalf("BuildSystemPrompt() error = %v", err)
	}
	if strings.Contains(withoutPlan, "## Plan") || strings.Contains(withoutPlan, "todo_write") {
		t.Fatalf("prompt without the tool must not mention the plan:\n%s", withoutPlan)
	}

	withPlan, err := BuildSystemPrompt(SystemPromptOptions{Goals: true, Plan: true})
	if err != nil {
		t.Fatalf("BuildSystemPrompt(Plan) error = %v", err)
	}
	for _, want := range []string{
		"## Plan",
		"`todo_write`",
		"cleared when the next turn starts",
	} {
		if !strings.Contains(withPlan, want) {
			t.Fatalf("main agent prompt is missing %q:\n%s", want, withPlan)
		}
	}
	// 计划不再挂在 goal 章节下：两段各自说自己的事。
	goalsSection := withPlan[strings.Index(withPlan, "## Goals"):strings.Index(withPlan, "## Plan")]
	if strings.Contains(goalsSection, "todo_write") {
		t.Fatalf("goals section still carries the plan:\n%s", goalsSection)
	}
}

// TestBuildRuntimeContextListsAgentInstructions 验证运行时上下文包含宿主环境，
// 并且只列出从仓库根目录到当前目录的 AGENTS.md 路径，不拼接正文。
func TestBuildRuntimeContextListsAgentInstructions(t *testing.T) {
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

	context, err := BuildRuntimeContext(RuntimeOptions{
		WorkingDirectory: workingDirectory,
		Shell:            "bash",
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
		"Time zone: `",
		"Git repository root: `" + root + "`",
		"## AGENTS.md instructions",
	}
	for _, value := range expected {
		if !strings.Contains(context, value) {
			t.Fatalf("runtime context does not contain %q:\n%s", value, context)
		}
	}
	// 时间戳一旦拼进静态上下文就会过时并误导模型，需要时间应当调用 bash。
	if strings.Contains(context, "Session started at") {
		t.Fatalf("runtime context must not embed a session timestamp:\n%s", context)
	}

	rootIndex := strings.Index(context, filepath.Join(root, "AGENTS.md"))
	serviceIndex := strings.Index(context, filepath.Join(service, "AGENTS.md"))
	packageIndex := strings.Index(
		context,
		filepath.Join(workingDirectory, "AGENTS.md"),
	)
	if rootIndex < 0 || serviceIndex <= rootIndex || packageIndex <= serviceIndex {
		t.Fatalf(
			"AGENTS.md order root/service/package = %d/%d/%d",
			rootIndex,
			serviceIndex,
			packageIndex,
		)
	}
	// 正文拼进上下文后模型就不会再打开文件，规则是否被读到也无从判断。
	for _, content := range []string{"root rule", "service rule", "package rule"} {
		if strings.Contains(context, content) {
			t.Fatalf("runtime context must not embed AGENTS.md content %q:\n%s", content, context)
		}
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
	})
	if err != nil {
		t.Fatalf("BuildRuntimeContext() error = %v", err)
	}
	if strings.Contains(context, "## Skills") {
		t.Fatalf("runtime context must not contain an empty skills section:\n%s", context)
	}
}

// TestBuildRuntimeContextSkipsEmptyAgentInstructions 验证空 AGENTS.md 不进路径清单。
func TestBuildRuntimeContextSkipsEmptyAgentInstructions(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create .git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), nil, 0o644); err != nil {
		t.Fatalf("write empty AGENTS.md: %v", err)
	}

	context, err := BuildRuntimeContext(RuntimeOptions{
		WorkingDirectory: root,
	})
	if err != nil {
		t.Fatalf("BuildRuntimeContext() error = %v", err)
	}
	if strings.Contains(context, "## AGENTS.md instructions") {
		t.Fatalf("runtime context lists an empty AGENTS.md:\n%s", context)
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
