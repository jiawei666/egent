package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/application/tool"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	"github.com/jiawei666/egent/infrastructure/skills"
)

// SkillToolName 是加载技能正文的模型工具名称。
const SkillToolName = "skill"

// skillTool 让模型按名称加载某个技能的完整指令。
//
// 工具只解析参数与渲染结果：技能目录与正文读取都在 skills 包里，
// 工具适配器不自己扫目录或解析 SKILL.md。
type skillTool struct {
	// resolver 按会话工作目录解析技能目录。
	resolver *skills.Resolver
}

// NewSkillTool 创建技能加载工具。
//
// resolver 为 nil 时工具保留，调用会返回"没有可用技能"的错误结果，
// 便于调用方不必为可选功能增加分支。
func NewSkillTool(resolver *skills.Resolver) *skillTool {
	return &skillTool{resolver: resolver}
}

// skillInput 是 skill 工具的参数。
type skillInput struct {
	// Name 是要加载的技能名称。
	Name string `json:"name"`
}

// Definition 返回 skill 工具的描述和参数 schema。
func (t *skillTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name:        SkillToolName,
		Description: "Load the full instructions for a skill listed in the session skill catalog.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"name":{
					"type":"string",
					"description":"Exact skill name from the session skill catalog."
				}
			},
			"required":["name"],
			"additionalProperties":false
		}`),
	}
}

// Execute 读取技能文件并返回完整指令和资源基准目录。
//
// 技能目录按本次会话的工作目录解析：会话不一定在启动目录里创建。
func (t *skillTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	if err := ctx.Err(); err != nil {
		return errorResult(err)
	}
	var input skillInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return errorResult(fmt.Errorf("name is required"))
	}

	catalog := t.resolver.Catalog(execution.WorkingDirectory)
	skill, ok := catalog.Lookup(name)
	if !ok {
		if available := skillNames(catalog); len(available) > 0 {
			return errorf(
				"unknown skill %q; available skills: %s",
				name,
				strings.Join(available, ", "),
			)
		}
		return errorf("unknown skill %q; no skills are available", name)
	}

	body, err := skills.LoadBody(skill)
	if err != nil {
		return errorResult(err)
	}
	return agenttool.ToolResult{Content: renderSkillContent(skill, body)}
}

// IsConcurrencySafe 报告只读的指令加载可以与其他工具并发。
func (t *skillTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// skillNames 返回按发现顺序排列的技能名称。
func skillNames(catalog *skills.Catalog) []string {
	if catalog == nil {
		return nil
	}
	discovered := catalog.List()
	names := make([]string, 0, len(discovered))
	for _, skill := range discovered {
		names = append(names, skill.Name)
	}
	return names
}

// renderSkillContent 把技能正文包装成带资源基准目录的工具结果。
func renderSkillContent(skill skills.Skill, body string) string {
	return fmt.Sprintf(
		"<skill_content name=%q>\n<skill_base_directory>%s</skill_base_directory>\n"+
			"<skill_instructions>\n%s\n</skill_instructions>\n</skill_content>",
		skill.Name,
		skill.Directory,
		body,
	)
}
