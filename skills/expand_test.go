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

// userTextMessage 构造一条用户输入消息。
func userTextMessage(text string) domain.Message {
	return domain.Message{
		Role:  domain.RoleUser,
		Parts: []domain.ContentPart{domain.TextPart{Text: text}},
	}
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

// TestExpandInjectsMentionedSkill 验证 $name 会追加一条来源为 skill 的消息。
func TestExpandInjectsMentionedSkill(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{"demo": "Follow these steps."})

	messages := catalog.Expand([]domain.Message{userTextMessage("$demo 帮我干活")})
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	if messages[0].Source.Kind != "" {
		t.Fatalf("the user message must stay untouched: %+v", messages[0].Source)
	}

	injected := messages[1]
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

// TestExpandIgnoresUnknownMentions 验证未知名称和普通文本不产生注入。
func TestExpandIgnoresUnknownMentions(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{"demo": "body"})

	for _, text := range []string{
		"没有点名",
		"$unknown 帮我干活",
		"$5 折扣",
		"$demo-extra 是别的技能",
	} {
		messages := catalog.Expand([]domain.Message{userTextMessage(text)})
		if len(messages) != 1 {
			t.Fatalf("%q produced %d messages, want 1", text, len(messages))
		}
	}
}

// TestExpandInjectsEachMentionOnce 验证多个点名按顺序注入且不重复。
func TestExpandInjectsEachMentionOnce(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{
		"alpha": "alpha body",
		"beta":  "beta body",
	})

	messages := catalog.Expand([]domain.Message{
		userTextMessage("$beta 然后 $alpha 再 $beta"),
	})
	if len(messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(messages))
	}
	if messages[1].Source.SkillName != "beta" {
		t.Fatalf("first injected = %q, want beta", messages[1].Source.SkillName)
	}
	if messages[2].Source.SkillName != "alpha" {
		t.Fatalf("second injected = %q, want alpha", messages[2].Source.SkillName)
	}
}

// TestExpandTruncatesLongBody 验证超长正文被截断并留下说明。
func TestExpandTruncatesLongBody(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{
		"huge": strings.Repeat("x", maxInjectBytes*2),
	})

	messages := catalog.Expand([]domain.Message{userTextMessage("$huge")})
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	text := messageTextOf(messages[1])
	if !strings.Contains(text, "已截断") {
		t.Fatalf("truncation notice is missing:\n%s", text[len(text)-200:])
	}
	if len(text) > maxInjectBytes+1024 {
		t.Fatalf("injected text is %d bytes, want it bounded", len(text))
	}
}

// TestExpandWithoutCatalog 验证没有技能目录时原样返回。
func TestExpandWithoutCatalog(t *testing.T) {
	var catalog *Catalog
	messages := []domain.Message{userTextMessage("$demo")}
	expanded := catalog.Expand(messages)
	if len(expanded) != 1 {
		t.Fatalf("messages = %d, want 1", len(expanded))
	}
}

// TestExpandLeavesAssistantMessagesAlone 验证只展开用户消息里的点名。
func TestExpandLeavesAssistantMessagesAlone(t *testing.T) {
	catalog := newExpandCatalog(t, map[string]string{"demo": "body"})

	messages := catalog.Expand([]domain.Message{{
		Role:  domain.RoleAssistant,
		Parts: []domain.ContentPart{domain.TextPart{Text: "$demo"}},
	}})
	if len(messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(messages))
	}
}
