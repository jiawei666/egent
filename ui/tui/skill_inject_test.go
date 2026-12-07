package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/skills"
)

// skillEntry 描述一个测试里要准备的技能。
type skillEntry struct {
	// name 是技能名，必须是小写 kebab-case。
	name string
	// description 是技能说明，为空时用默认说明。
	description string
	// body 是技能正文。
	body string
}

// newSkillCatalogWith 在临时仓库里准备若干个技能并加载为技能目录。
func newSkillCatalogWith(t *testing.T, entries ...skillEntry) *skills.Catalog {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create repository marker: %v", err)
	}
	for _, entry := range entries {
		directory := filepath.Join(root, ".agents", "skills", entry.name)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatalf("create skill directory: %v", err)
		}
		description := entry.description
		if description == "" {
			description = "demo skill"
		}
		content := "---\nname: " + entry.name + "\ndescription: " + description +
			"\n---\n\n" + entry.body
		if err := os.WriteFile(filepath.Join(directory, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatalf("write skill file: %v", err)
		}
	}
	catalog, err := skills.Load(skills.Options{
		WorkingDirectory: root,
		HomeDirectory:    t.TempDir(),
	})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	return catalog
}

// newSkillCatalog 在临时目录里准备一个技能并加载目录。
func newSkillCatalog(t *testing.T, name string, body string) *skills.Catalog {
	t.Helper()
	return newSkillCatalogWith(t, skillEntry{name: name, body: body})
}

// fixedSkills 返回始终指向同一技能目录的查询函数。
func fixedSkills(catalog *skills.Catalog) func(string) *skills.Catalog {
	return func(string) *skills.Catalog { return catalog }
}

// TestSubmitInjectsMentionedSkill 验证 / 点名的技能随输入一起发给 Runtime。
func TestSubmitInjectsMentionedSkill(t *testing.T) {
	client := &slashTestClient{manager: newTUITestManager(t)}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.skillsFor = fixedSkills(newSkillCatalog(t, "demo", "Follow the release steps."))

	current.composer.SetValue("/demo 发布 0.4.0")
	current.composer.CursorEnd()

	command := current.submit()
	if command == nil {
		t.Fatalf("submit() returned nil")
	}
	drainCommand(command)

	if len(client.startedTurns) != 1 {
		t.Fatalf("started turns = %d, want 1", len(client.startedTurns))
	}
	messages := client.startedTurns[0].Input.Messages
	if len(messages) != 2 {
		t.Fatalf("input messages = %d, want 2", len(messages))
	}
	if messages[0].Source.Kind != domain.MessageSourceUser {
		t.Fatalf("first source = %q, want user", messages[0].Source.Kind)
	}

	injected := messages[1]
	if injected.Source.Kind != domain.MessageSourceSkill {
		t.Fatalf("second source = %q, want skill", injected.Source.Kind)
	}
	if injected.Source.SkillName != "demo" {
		t.Fatalf("skill name = %q, want demo", injected.Source.SkillName)
	}
	text := messageText(injected)
	for _, want := range []string{"<skill>", "<name>demo</name>", "Follow the release steps."} {
		if !strings.Contains(text, want) {
			t.Fatalf("injected message is missing %q:\n%s", want, text)
		}
	}
}

// TestSubmitWithoutMentionSendsOneMessage 验证没有点名时不额外注入。
func TestSubmitWithoutMentionSendsOneMessage(t *testing.T) {
	client := &slashTestClient{manager: newTUITestManager(t)}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.skillsFor = fixedSkills(newSkillCatalog(t, "demo", "body"))

	current.composer.SetValue("普通请求")
	current.composer.CursorEnd()

	drainCommand(current.submit())

	if len(client.startedTurns) != 1 {
		t.Fatalf("started turns = %d, want 1", len(client.startedTurns))
	}
	if got := len(client.startedTurns[0].Input.Messages); got != 1 {
		t.Fatalf("input messages = %d, want 1", got)
	}
}

// TestRestoreHistoryRendersSkillAsNotice 验证恢复历史时技能消息显示成一行提示。
func TestRestoreHistoryRendersSkillAsNotice(t *testing.T) {
	current := testModel(t)
	current.restoreHistory([]domain.Message{{
		ID:    "skill-1",
		Role:  domain.RoleUser,
		Parts: []domain.ContentPart{domain.TextPart{Text: "<skill>…一大段正文…</skill>"}},
		Source: domain.MessageSource{
			Kind:      domain.MessageSourceSkill,
			SkillName: "demo",
		},
	}})

	view := current.transcriptView()
	if strings.Contains(view, "<skill>") {
		t.Fatalf("transcript must not render the raw skill body:\n%s", view)
	}
	if !strings.Contains(view, "Loaded skill demo") {
		t.Fatalf("transcript is missing the skill notice:\n%s", view)
	}
}

// drainCommand 执行提交返回的命令，展开 tea.Batch 中的子命令。
func drainCommand(command tea.Cmd) {
	if command == nil {
		return
	}
	message := command()
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, item := range batch {
			if item != nil {
				item()
			}
		}
	}
}

// TestSlashMenuFollowsSessionDirectory 验证斜杠菜单按当前会话目录解析技能：
// 在别的目录新建会话后，菜单列出该目录的项目技能而不是启动目录那一份。
func TestSlashMenuFollowsSessionDirectory(t *testing.T) {
	current := testModel(t)
	startCatalog := newSkillCatalogWith(t, skillEntry{name: "start-release", body: "start"})
	sessionCatalog := newSkillCatalogWith(t, skillEntry{name: "session-debug", body: "session"})
	current.skillsFor = func(directory string) *skills.Catalog {
		if directory == "/tmp/other-project" {
			return sessionCatalog
		}
		return startCatalog
	}

	current.composer.SetValue("/")
	current.composer.CursorEnd()
	current.syncSlashMenu()
	if !hasSlashCommand(current.matchingSlashCommands(), "start-release") {
		t.Fatal("menu is missing the start directory skill")
	}
	if hasSlashCommand(current.matchingSlashCommands(), "session-debug") {
		t.Fatal("menu leaked the session directory skill")
	}

	current.workingDirectory = "/tmp/other-project"
	current.syncSlashMenu()
	if !hasSlashCommand(current.matchingSlashCommands(), "session-debug") {
		t.Fatal("menu is missing the session directory skill")
	}
	if hasSlashCommand(current.matchingSlashCommands(), "start-release") {
		t.Fatal("menu still lists the start directory skill")
	}
}

// hasSlashCommand 报告匹配结果里是否有该名字的命令。
func hasSlashCommand(commands []slashCommand, name string) bool {
	for _, command := range commands {
		if command.name == name {
			return true
		}
	}
	return false
}
