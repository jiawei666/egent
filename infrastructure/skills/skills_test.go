package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

func Test技能清单与点名展开(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".agents", "skills", "review")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "SKILL.md")
	const content = "---\nname: review\ndescription: 代码审查\n---\n检查错误处理"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := Load(Options{WorkingDirectory: root})
	if err != nil {
		t.Fatal(err)
	}
	want := Skill{Name: "review", Description: "代码审查", Path: path, Directory: dir, Source: SkillSourceProject}
	if list := catalog.List(); len(list) != 1 || list[0] != want {
		t.Fatalf("技能清单不符 %v", list)
	}
	message, ok := catalog.Expand(want.Name)
	if !ok || message.Source.Kind != convmessage.MessageSourceSkill ||
		message.Source.SkillName != want.Name || !strings.Contains(messageText(message), "检查错误处理") {
		t.Fatalf("技能正文展开不符 %v", message)
	}
	if _, ok := catalog.Expand("missing"); ok || catalog.Has("missing") {
		t.Fatal("未知技能不应可用")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := catalog.Expand(want.Name); ok || !catalog.Has(want.Name) {
		t.Fatal("正文失效后技能仍在清单中，但应无法展开")
	}
}
