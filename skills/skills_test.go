package skills

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// writeSkill 在指定目录写入一个 SKILL.md 文件。
func writeSkill(t *testing.T, directory, content string) {
	t.Helper()
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatalf("create skill directory: %v", err)
	}
	path := filepath.Join(directory, skillFileName)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write skill file: %v", err)
	}
}

// newRepository 创建一个带 .git 标记的临时仓库。
func newRepository(t *testing.T) (root string, workingDirectory string) {
	t.Helper()
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create repository marker: %v", err)
	}
	workingDirectory = filepath.Join(root, "packages", "app")
	if err := os.MkdirAll(workingDirectory, 0o755); err != nil {
		t.Fatalf("create working directory: %v", err)
	}
	return root, workingDirectory
}

// TestLoadDiscoversProjectAndUserSkills 验证项目级和用户级技能都能被发现。
func TestLoadDiscoversProjectAndUserSkills(t *testing.T) {
	root, workingDirectory := newRepository(t)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "release"), `---
name: release
description: Publish the project.
---

Release steps.
`)
	home := t.TempDir()
	writeSkill(t, filepath.Join(home, ".agents", "skills", "debug"), `---
name: debug
description: Debug a failure.
---

Debug steps.
`)

	catalog, err := Load(Options{
		WorkingDirectory: workingDirectory,
		HomeDirectory:    home,
	})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	names := make([]string, 0, 2)
	for _, skill := range catalog.List() {
		names = append(names, skill.Name)
	}
	if strings.Join(names, ",") != "debug,release" {
		t.Fatalf("unexpected skills: %v", names)
	}

	skill, ok := catalog.Lookup("release")
	if !ok {
		t.Fatalf("release skill is missing")
	}
	if skill.Source != SourceProject {
		t.Fatalf("unexpected source: %s", skill.Source)
	}
	if skill.Directory != filepath.Join(root, ".agents", "skills", "release") {
		t.Fatalf("unexpected directory: %s", skill.Directory)
	}
}

// TestLoadPrefersNearestProjectRoot 验证离工作目录更近的同名技能胜出。
func TestLoadPrefersNearestProjectRoot(t *testing.T) {
	root, workingDirectory := newRepository(t)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "build"), `---
name: build
description: Root build.
---
`)
	writeSkill(t, filepath.Join(workingDirectory, ".agents", "skills", "build"), `---
name: build
description: Nested build.
---
`)

	catalog, err := Load(Options{WorkingDirectory: workingDirectory})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	skill, ok := catalog.Lookup("build")
	if !ok {
		t.Fatalf("build skill is missing")
	}
	if skill.Description != "Nested build." {
		t.Fatalf("unexpected description: %q", skill.Description)
	}
}

// TestLoadSkipsInvalidSkills 验证非法定义被跳过而不影响其他技能。
func TestLoadSkipsInvalidSkills(t *testing.T) {
	root, workingDirectory := newRepository(t)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "bad-name"), `---
name: Bad_Name
description: Invalid name.
---
`)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "no-description"), `---
name: no-description
---
`)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "no-frontmatter"), `Just text.
`)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "good"), `---
name: good
description: Works.
---
`)

	catalog, err := Load(Options{WorkingDirectory: workingDirectory})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	if len(catalog.List()) != 1 {
		t.Fatalf("unexpected skills: %v", catalog.List())
	}
	if _, ok := catalog.Lookup("good"); !ok {
		t.Fatalf("good skill is missing")
	}
}

// TestLoadAcceptsFlatSkillFile 验证根目录下的单个 .md 文件也算一个技能。
func TestLoadAcceptsFlatSkillFile(t *testing.T) {
	root, workingDirectory := newRepository(t)
	directory := filepath.Join(root, ".agents", "skills")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatalf("create skill directory: %v", err)
	}
	content := "---\nname: flat\ndescription: Flat skill.\n---\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(directory, "flat.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write flat skill: %v", err)
	}

	catalog, err := Load(Options{WorkingDirectory: workingDirectory})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	skill, ok := catalog.Lookup("flat")
	if !ok {
		t.Fatalf("flat skill is missing")
	}
	if skill.Directory != directory {
		t.Fatalf("unexpected directory: %s", skill.Directory)
	}
}

// TestCatalogPromptSectionListsSkills 验证清单只包含名称和说明。
func TestCatalogPromptSectionListsSkills(t *testing.T) {
	root, workingDirectory := newRepository(t)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "release"), `---
name: release
description: |
  Publish the project to npm.
  Requires credentials.
---

Secret body text.
`)

	catalog, err := Load(Options{WorkingDirectory: workingDirectory})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	section := catalog.PromptSection()
	for _, want := range []string{
		"## Skills",
		"`release`: Publish the project to npm. Requires credentials.",
		"`skill` tool",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("prompt section missing %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "Secret body text.") {
		t.Fatalf("prompt section must not inline skill bodies:\n%s", section)
	}
}

// TestToolExecuteReturnsInstructions 验证 skill 工具返回正文和基准目录。
func TestToolExecuteReturnsInstructions(t *testing.T) {
	root, workingDirectory := newRepository(t)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "release"), `---
name: release
description: Publish the project.
---

Run the release script.
`)

	catalog, err := Load(Options{WorkingDirectory: workingDirectory})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	tool := NewTool(catalog)
	if tool.Definition().Name != ToolName {
		t.Fatalf("unexpected tool name: %s", tool.Definition().Name)
	}

	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"name":"release"}`),
	)
	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	for _, want := range []string{
		`<skill_content name="release">`,
		"Run the release script.",
		"<skill_base_directory>" + filepath.Join(root, ".agents", "skills", "release"),
	} {
		if !strings.Contains(result.Content, want) {
			t.Fatalf("result missing %q:\n%s", want, result.Content)
		}
	}
}

// TestToolExecuteRejectsUnknownSkill 验证未知名称返回失败结果并列出可用技能。
func TestToolExecuteRejectsUnknownSkill(t *testing.T) {
	root, workingDirectory := newRepository(t)
	writeSkill(t, filepath.Join(root, ".agents", "skills", "release"), `---
name: release
description: Publish the project.
---
Body.
`)

	catalog, err := Load(Options{WorkingDirectory: workingDirectory})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	result := NewTool(catalog).Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"name":"missing"}`),
	)
	if !result.IsError {
		t.Fatalf("expected error result")
	}
	if !strings.Contains(result.Content, "unknown skill") {
		t.Fatalf("unexpected message: %s", result.Content)
	}
	if !strings.Contains(result.Content, "release") {
		t.Fatalf("available skills are not listed: %s", result.Content)
	}
}

// TestToolWithEmptyCatalog 验证没有技能时工具返回明确的失败结果。
func TestToolWithEmptyCatalog(t *testing.T) {
	result := NewTool(nil).Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"name":"release"}`),
	)
	if !result.IsError {
		t.Fatalf("expected error result")
	}
	if !strings.Contains(result.Content, "no skills are available") {
		t.Fatalf("unexpected message: %s", result.Content)
	}
}

// TestParseSkillFileHandlesQuotesAndFoldedScalars 验证 frontmatter 解析细节。
func TestParseSkillFileHandlesQuotesAndFoldedScalars(t *testing.T) {
	content := "\ufeff---\r\n" +
		"name: 'single-quoted'\r\n" +
		"description: >-\r\n" +
		"  folded line one\r\n" +
		"  folded line two\r\n" +
		"---\r\n" +
		"\r\nBody text.\r\n"

	fields, body, err := parseSkillFile(content)
	if err != nil {
		t.Fatalf("parse skill file: %v", err)
	}
	if fields["name"] != "single-quoted" {
		t.Fatalf("unexpected name: %q", fields["name"])
	}
	if fields["description"] != "folded line one folded line two" {
		t.Fatalf("unexpected description: %q", fields["description"])
	}
	if body != "Body text." {
		t.Fatalf("unexpected body: %q", body)
	}
}

// TestParseSkillFileIgnoresNestedFields 验证嵌套映射不会导致整份定义失效。
func TestParseSkillFileIgnoresNestedFields(t *testing.T) {
	content := "---\n" +
		"name: nested\n" +
		"description: Nested metadata.\n" +
		"metadata:\n" +
		"  version: \"42\"\n" +
		"  owner: someone\n" +
		"---\n\nBody.\n"

	fields, body, err := parseSkillFile(content)
	if err != nil {
		t.Fatalf("parse skill file: %v", err)
	}
	if fields["name"] != "nested" || fields["description"] != "Nested metadata." {
		t.Fatalf("unexpected fields: %v", fields)
	}
	if body != "Body." {
		t.Fatalf("unexpected body: %q", body)
	}
}
