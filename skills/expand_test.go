package skills

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// newExpandCatalog 在临时仓库里准备技能并加载目录。
func newExpandCatalog(t *testing.T, bodies map[string]string) *Catalog {
	t.Helper()
	root, workingDirectory := newRepository(t)
	for name, body := range bodies {
		writeSkill(
			t,
			filepath.Join(root, ".agents", "skills", name),
			"---\nname: "+name+"\ndescription: demo skill\n---\n\n"+body,
		)
	}
	catalog, err := Load(Options{WorkingDirectory: workingDirectory})
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	return catalog
}

// messageTextOf 取出消息的纯文本，便于断言。
func messageTextOf(message domain.Message) string {
	var builder strings.Builder
	for _, part := range message.Parts {
		if value, ok := part.(domain.TextPart); ok {
			builder.WriteString(value.Text)
		}
	}
	return builder.String()
}

// TestMentionedSkillMessagesInjectsMentionedSkill 验证 /name 会返回一条
// 来源为 skill 的正文消息。
func TestMentionedSkillMessagesInjectsMentionedSkill(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{"demo": "Follow these steps."})

	messages := catalog.MentionedSkillMessages("/demo 帮我干活")
	if len(messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(messages))
	}

	injected := messages[0]
	if injected.Role != domain.RoleUser {
		t.Fatalf("injected role = %q, want user", injected.Role)
	}
	if injected.Source.Kind != domain.MessageSourceSkill {
		t.Fatalf("injected source = %q, want skill", injected.Source.Kind)
	}
	if injected.Source.SkillName != "demo" {
		t.Fatalf("injected skill name = %q, want demo", injected.Source.SkillName)
	}

	text := messageTextOf(injected)
	for _, want := range []string{
		"<skill>",
		"<name>demo</name>",
		"<path>",
		"Follow these steps.",
		"</skill>",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("injected text is missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(text, filepath.Join(".agents", "skills", "demo")) {
		t.Fatalf("injected text is missing the skill path:\n%s", text)
	}
}

// TestMentionedSkillMessagesIgnoresUnknownMentions 验证未知名称和普通文本
// 不产生技能正文消息。
func TestMentionedSkillMessagesIgnoresUnknownMentions(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{"demo": "body"})

	for _, text := range []string{
		"没有点名",
		"/unknown 帮我干活",
		"/5 折扣",
		"/demo-extra 是别的技能",
		"看 docs/demo 文件",
		"看 /Users/demo 目录",
	} {
		messages := catalog.MentionedSkillMessages(text)
		if len(messages) != 0 {
			t.Fatalf("%q produced %d messages, want 0", text, len(messages))
		}
	}
}

// TestMentionedSkillMessagesInjectsEachMentionOnce 验证多个点名按顺序返回
// 且不重复。
func TestMentionedSkillMessagesInjectsEachMentionOnce(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{
		"alpha": "alpha body",
		"beta":  "beta body",
	})

	messages := catalog.MentionedSkillMessages("/beta 然后 /alpha 再 /beta")
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	if messages[0].Source.SkillName != "beta" {
		t.Fatalf("first injected = %q, want beta", messages[0].Source.SkillName)
	}
	if messages[1].Source.SkillName != "alpha" {
		t.Fatalf("second injected = %q, want alpha", messages[1].Source.SkillName)
	}
}

// TestMentionedSkillMessagesTruncatesLongBody 验证超长正文被截断并留下说明。
func TestMentionedSkillMessagesTruncatesLongBody(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{
		"huge": strings.Repeat("x", maxInjectBytes*2),
	})

	messages := catalog.MentionedSkillMessages("/huge")
	if len(messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(messages))
	}
	text := messageTextOf(messages[0])
	if !strings.Contains(text, "已截断") {
		t.Fatalf("truncation notice is missing:\n%s", text[len(text)-200:])
	}
	if len(text) > maxInjectBytes+1024 {
		t.Fatalf("injected text is %d bytes, want it bounded", len(text))
	}
}

// TestMentionedSkillMessagesWithoutCatalog 验证没有技能目录时返回空结果。
func TestMentionedSkillMessagesWithoutCatalog(t *testing.T) {
	var catalog *Catalog
	if messages := catalog.MentionedSkillMessages("/demo"); len(messages) != 0 {
		t.Fatalf("messages = %d, want 0", len(messages))
	}
}
