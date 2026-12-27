package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// skillsTestClient 只实现切换工作目录会碰到的内核调用。
//
// 其余方法由内嵌的 Client 接口占位：断言里的链路如果碰到别的方法就会 panic，
// 说明这条用例盖住的流程比预期的宽。
type skillsTestClient struct {
	Client
	// skills 按工作目录准备技能目录。
	skills map[string][]*egentv2.SkillInfo
	// queried 记录被查过的目录顺序。
	queried []string
}

// ListSkills 返回该目录下的技能目录。
func (c *skillsTestClient) ListSkills(
	_ context.Context,
	directory string,
) ([]*egentv2.SkillInfo, error) {
	c.queried = append(c.queried, directory)
	return c.skills[directory], nil
}

// HoldSession 表示会话持有成功。
func (c *skillsTestClient) HoldSession(context.Context, string) error { return nil }

// Goal 表示会话没有持久目标。
func (c *skillsTestClient) Goal(context.Context, string) (*egentv2.Goal, error) {
	return nil, nil
}

// Todos 表示会话没有清单。
func (c *skillsTestClient) Todos(
	context.Context,
	string,
) ([]*egentv2.TodoItem, error) {
	return nil, nil
}

// runCommands 执行命令并把结果交回界面，递归展开批量命令。
func runCommands(t *testing.T, m *model, command tea.Cmd) {
	t.Helper()
	if command == nil {
		return
	}
	message := command()
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, nested := range batch {
			runCommands(t, m, nested)
		}
		return
	}
	_, next := m.Update(message)
	runCommands(t, m, next)
}

// skillsTestModel 创建带假内核的界面模型，工作目录和尺寸都已就绪。
func skillsTestModel(client Client, directory string) *model {
	m := newModel(context.Background(), client, Options{
		ModelName:        "test-model",
		ContextWindow:    100000,
		WorkingDirectory: directory,
	})
	m.width = 140
	m.height = 40
	m.ready = true
	m.relayout()
	return m
}

// skillNames 把技能目录压成名字，断言只关心清单内容。
func skillNames(skills []*egentv2.SkillInfo) string {
	names := make([]string, 0, len(skills))
	for _, skill := range skills {
		names = append(names, skill.GetName())
	}
	return strings.Join(names, ",")
}

// Test工作目录切换后重新查技能目录 锁住技能清单跟会话工作目录走：切到别的
// 目录的会话或按新目录新建会话后，斜杠菜单的候选换成新目录的技能，既不残留
// 上一个项目的清单，也不继续查旧目录。
func Test工作目录切换后重新查技能目录(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	client := &skillsTestClient{skills: map[string][]*egentv2.SkillInfo{
		first:  {{Name: "first-skill", Description: "第一个目录的技能"}},
		second: {{Name: "second-skill", Description: "第二个目录的技能"}},
	}}

	t.Run("切到别的目录的会话", func(t *testing.T) {
		m := skillsTestModel(client, first)
		runCommands(t, m, m.loadSkillsCommand())
		if got := skillNames(m.skills); got != "first-skill" {
			t.Fatalf("启动目录的技能 = %q，期望 first-skill", got)
		}

		runCommands(t, m, m.handleSessionResumed(sessionResumedMessage{
			snapshot: &egentv2.SessionSnapshot{
				Session: &egentv2.Session{Id: "session_second", WorkingDir: second},
			},
			entry: &egentv2.SessionSummary{
				Session: &egentv2.Session{Id: "session_second", WorkingDir: second},
			},
		}))
		if m.workingDirectory != second {
			t.Fatalf("工作目录 = %q，期望 %q", m.workingDirectory, second)
		}
		if got := skillNames(m.skills); got != "second-skill" {
			t.Errorf("切换后的技能 = %q，期望 second-skill", got)
		}
	})

	t.Run("按新目录新建会话", func(t *testing.T) {
		m := skillsTestModel(client, first)
		runCommands(t, m, m.loadSkillsCommand())
		if got := skillNames(m.skills); got != "first-skill" {
			t.Fatalf("启动目录的技能 = %q，期望 first-skill", got)
		}

		client.queried = nil
		m.switcherOpen = true
		m.setDirectoryInput(true)
		m.setComposerValue(second)
		command := m.confirmNewSession()
		// 查询结果还没回来时不能还挂着上一个目录的技能：斜杠菜单会把它当成
		// 新目录的候选，而回来的结果又因为目录对不上被丢掉。
		if m.skills != nil {
			t.Errorf("目录已切换但仍留着上一个目录的技能 %q", skillNames(m.skills))
		}
		runCommands(t, m, command)

		if m.workingDirectory != second {
			t.Fatalf("工作目录 = %q，期望 %q", m.workingDirectory, second)
		}
		if len(client.queried) != 1 || client.queried[0] != second {
			t.Errorf("技能查询目录 = %v，期望只查 %q", client.queried, second)
		}
		if got := skillNames(m.skills); got != "second-skill" {
			t.Errorf("新建会话后的技能 = %q，期望 second-skill", got)
		}
		// 菜单候选跟着新清单走，新目录的技能要能被 / 补全找到。
		m.setComposerValue("/second")
		m.syncSlashMenu()
		if matches := m.matchingSlashCommands(); len(matches) != 1 ||
			matches[0].name != "second-skill" {
			t.Errorf("斜杠候选 = %v，期望只有 second-skill", matches)
		}
	})
}
