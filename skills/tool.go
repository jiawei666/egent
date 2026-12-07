package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// ToolName 是加载技能正文的模型工具名称。
const ToolName = "skill"

// Tool 让模型按名称加载某个技能的完整指令。
type Tool struct {
	// resolver 按会话工作目录解析技能目录。
	resolver *Resolver
}

// NewTool 创建技能加载工具。
//
// resolver 为 nil 时工具保留，调用会返回“没有可用技能”的错误结果，
// 便于调用方不必为可选功能增加分支。
func NewTool(resolver *Resolver) *Tool {
	return &Tool{resolver: resolver}
}

// skillInput 是 skill 工具的参数。
type skillInput struct {
	// Name 是要加载的技能名称。
	Name string `json:"name"`
}

// Definition 返回 skill 工具的描述和参数 schema。
func (t *Tool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: ToolName,
		Description: "Load the full instructions for a skill listed in the session " +
			"skill catalog. Call it before acting on a task that names or clearly " +
			"matches a skill, then follow the returned instructions.",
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
func (t *Tool) Execute(
	ctx context.Context,
	execution domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
	if err := ctx.Err(); err != nil {
		return errorResult(err)
	}
	var input skillInput
	if len(arguments) > 0 {
		if err := json.Unmarshal(arguments, &input); err != nil {
			return errorResult(fmt.Errorf("decode tool arguments: %w", err))
		}
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return errorResult(fmt.Errorf("name is required"))
	}

	catalog := t.resolver.Catalog(execution.WorkingDirectory)
	skill, ok := catalog.Lookup(name)
	if !ok {
		if available := catalog.names(); len(available) > 0 {
			return errorResult(fmt.Errorf(
				"unknown skill %q; available skills: %s",
				name,
				strings.Join(available, ", "),
			))
		}
		return errorResult(fmt.Errorf("unknown skill %q; no skills are available", name))
	}

	data, err := os.ReadFile(skill.Path)
	if err != nil {
		return errorResult(fmt.Errorf("read skill %q: %w", name, err))
	}
	fields, body, err := parseSkillFile(string(data))
	if err != nil {
		return errorResult(fmt.Errorf("parse skill %q: %w", name, err))
	}
	if declared := strings.TrimSpace(fields["name"]); declared != "" && declared != skill.Name {
		return errorResult(fmt.Errorf(
			"skill %q changed its name to %q; reload the session to refresh the catalog",
			skill.Name,
			declared,
		))
	}
	if body == "" {
		return errorResult(fmt.Errorf("skill %q has no instructions", skill.Name))
	}

	return domain.ToolResult{Content: renderSkillContent(skill, body)}
}

// IsConcurrencySafe 报告只读的指令加载可以与其他工具并发。
func (t *Tool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}

// names 返回按发现顺序排列的技能名称。
func (c *Catalog) names() []string {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.skills))
	for _, skill := range c.skills {
		names = append(names, skill.Name)
	}
	return names
}

// renderSkillContent 把技能正文包装成带资源基准目录的工具结果。
func renderSkillContent(skill Skill, body string) string {
	return fmt.Sprintf(
		"<skill_content name=%q>\n<skill_base_directory>%s</skill_base_directory>\n"+
			"<skill_instructions>\n%s\n</skill_instructions>\n</skill_content>",
		skill.Name,
		skill.Directory,
		body,
	)
}

// errorResult 把错误转换为标记失败的领域工具结果。
func errorResult(err error) domain.ToolResult {
	return domain.ToolResult{Content: err.Error(), IsError: true}
}
