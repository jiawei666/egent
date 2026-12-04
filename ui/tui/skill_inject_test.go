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

// newSkillCatalog 在临时目录里准备一个技能并加载目录。
func newSkillCatalog(t *testing.T, name string, body string) *skills.Catalog {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create repository marker: %v", err)
	}
	directory := filepath.Join(root, ".agents", "skills", name)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatalf("create skill directory: %v", err)
	}
	content := "---\nname: " + name + "\ndescription: demo skill\n---\n\n" + body
	if err := os.WriteFile(filepath.Join(directory, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write skill file: %v", err)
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

// TestSubmitInjectsMentionedSkill 验证 / 点名的技能随输入一起发给 Runtime。
func TestSubmitInjectsMentionedSkill(t *testing.T) {
	client := &slashTestClient{manager: newTUITestManager(t)}
	current := testModel(t)
	current.client = client
	current.sessionReady = true
	current.skills = newSkillCatalog(t, "demo", "Follow the release steps.")
	current.skillChoices = current.skills.List()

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
	current.skills = newSkillCatalog(t, "demo", "body")
	current.skillChoices = current.skills.List()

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
