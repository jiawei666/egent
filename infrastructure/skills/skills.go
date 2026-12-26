// Package skills 发现工作区中的 Agent Skills，并渲染注入模型的技能清单。
package skills

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jiawei666/egent/infrastructure/workspace"
)

const (
	// agentsDirectoryName 是存放 Agent 级配置的目录名。
	agentsDirectoryName = ".agents"
	// skillsDirectoryName 是技能根目录名。
	skillsDirectoryName = "skills"
	// skillFileName 是技能定义文件名。
	skillFileName = "SKILL.md"
	// maxCatalogBytes 是技能清单注入运行时上下文的字节上限。
	maxCatalogBytes = 16 * 1024
	// maxDescriptionLength 是清单中单条说明保留的最大字符数。
	maxDescriptionLength = 400
)

// Options 描述技能发现所需的目录信息。
type Options struct {
	// WorkingDirectory 是当前工作目录，用于确定项目级技能根目录。
	WorkingDirectory string
	// HomeDirectory 是用户主目录，为空时跳过用户级技能。
	HomeDirectory string
}

// Catalog 保存一次会话可用的技能集合。
type Catalog struct {
	// skills 按发现顺序保存去重后的技能，后发现的同名技能覆盖先发现的。
	skills []Skill
	// byName 提供按名称的常数时间查找。
	byName map[string]Skill
}

// Load 按项目级和用户级技能根目录发现技能。
//
// 单个根目录不可读或单个文件不合法时记录告警并跳过，不影响其余技能。
func Load(options Options) (*Catalog, error) {
	workingDirectory := strings.TrimSpace(options.WorkingDirectory)
	if workingDirectory == "" {
		return nil, fmt.Errorf("skills: working directory is required")
	}
	absoluteDirectory, err := filepath.Abs(workingDirectory)
	if err != nil {
		return nil, fmt.Errorf("skills: resolve working directory: %w", err)
	}
	absoluteDirectory = filepath.Clean(absoluteDirectory)

	root, err := workspace.RepositoryRoot(absoluteDirectory)
	if err != nil {
		return nil, err
	}
	directories, err := workspace.Directories(root, absoluteDirectory)
	if err != nil {
		return nil, err
	}

	// 优先级从低到高：用户级技能 < 仓库根目录 < 更靠近工作目录的项目技能。
	roots := make([]skillRoot, 0, len(directories)+1)
	if home := strings.TrimSpace(options.HomeDirectory); home != "" {
		roots = append(roots, skillRoot{
			path:   filepath.Join(home, agentsDirectoryName, skillsDirectoryName),
			source: SkillSourceUser,
		})
	}
	for _, directory := range directories {
		roots = append(roots, skillRoot{
			path:   filepath.Join(directory, agentsDirectoryName, skillsDirectoryName),
			source: SkillSourceProject,
		})
	}

	catalog := &Catalog{byName: make(map[string]Skill)}
	for _, root := range roots {
		found, err := scanRoot(root)
		if err != nil {
			slog.Warn(
				"skip skills root",
				"root", root.path,
				"error", err,
			)
			continue
		}
		for _, skill := range found {
			if previous, exists := catalog.byName[skill.Name]; exists {
				slog.Debug(
					"skill overrides earlier definition",
					"skill", skill.Name,
					"path", skill.Path,
					"shadowed", previous.Path,
				)
				for index := range catalog.skills {
					if catalog.skills[index].Name == skill.Name {
						catalog.skills[index] = skill
						break
					}
				}
				catalog.byName[skill.Name] = skill
				continue
			}
			catalog.skills = append(catalog.skills, skill)
			catalog.byName[skill.Name] = skill
		}
	}
	return catalog, nil
}

// skillRoot 描述一个技能根目录及其来源。
type skillRoot struct {
	// path 是技能根目录的绝对路径。
	path string
	// source 是该根目录对应的来源层级。
	source SkillSource
}

// scanRoot 列出单个技能根目录下直接子项定义的技能。
func scanRoot(root skillRoot) ([]Skill, error) {
	entries, err := os.ReadDir(root.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("skills: read root %s: %w", root.path, err)
	}

	found := make([]Skill, 0, len(entries))
	for _, entry := range entries {
		path := ""
		directory := ""
		switch {
		case entry.IsDir():
			path = filepath.Join(root.path, entry.Name(), skillFileName)
			directory = filepath.Join(root.path, entry.Name())
		case strings.HasSuffix(entry.Name(), ".md"):
			path = filepath.Join(root.path, entry.Name())
			directory = root.path
		default:
			continue
		}

		skill, err := loadSkillFile(path, directory, root.source)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			slog.Warn("skip invalid skill", "path", path, "error", err)
			continue
		}
		found = append(found, skill)
	}

	sort.Slice(found, func(i, j int) bool {
		return found[i].Name < found[j].Name
	})
	return found, nil
}

// loadSkillFile 读取并校验一个 SKILL.md 文件。
func loadSkillFile(path, directory string, source SkillSource) (Skill, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Skill{}, err
	}
	fields, _, err := parseSkillFile(string(data))
	if err != nil {
		return Skill{}, err
	}

	name := strings.TrimSpace(fields["name"])
	if err := validateSkillName(name); err != nil {
		return Skill{}, err
	}
	description := strings.TrimSpace(fields["description"])
	if description == "" {
		return Skill{}, fmt.Errorf("skills: %s: description is required", path)
	}
	return Skill{
		Name:        name,
		Description: description,
		Path:        path,
		Directory:   directory,
		Source:      source,
	}, nil
}

// LoadBody 读取一个已发现技能的正文。
//
// 读盘、frontmatter 解析和名称一致性属于正文能力；把正文渲染成模型工具结果
// 还是注入消息，由调用方决定。名称在发现后被改动时要求重新加载目录，
// 否则清单里的名称与正文对不上。
func LoadBody(skill Skill) (string, error) {
	data, err := os.ReadFile(skill.Path)
	if err != nil {
		return "", fmt.Errorf("read skill %q: %w", skill.Name, err)
	}
	fields, body, err := parseSkillFile(string(data))
	if err != nil {
		return "", fmt.Errorf("parse skill %q: %w", skill.Name, err)
	}
	if declared := strings.TrimSpace(fields["name"]); declared != "" && declared != skill.Name {
		return "", fmt.Errorf(
			"skill %q changed its name to %q; reload the session to refresh the catalog",
			skill.Name,
			declared,
		)
	}
	if body == "" {
		return "", fmt.Errorf("skill %q has no instructions", skill.Name)
	}
	return body, nil
}

// List 返回按发现顺序排列的技能副本。
func (c *Catalog) List() []Skill {
	if c == nil {
		return nil
	}
	return append([]Skill(nil), c.skills...)
}

// Empty 报告是否没有发现任何技能。
func (c *Catalog) Empty() bool {
	return c == nil || len(c.skills) == 0
}

// Has 报告是否发现了指定名称的技能。
func (c *Catalog) Has(name string) bool {
	_, ok := c.Lookup(name)
	return ok
}

// Lookup 按名称返回已发现的技能。
func (c *Catalog) Lookup(name string) (Skill, bool) {
	if c == nil {
		return Skill{}, false
	}
	skill, ok := c.byName[strings.TrimSpace(name)]
	return skill, ok
}

// PromptSection 渲染注入运行时上下文的技能清单小节。
//
// 清单只包含名称和一行说明，正文由 skill 工具按需加载。
func (c *Catalog) PromptSection() string {
	if c.Empty() {
		return ""
	}

	var builder strings.Builder
	builder.WriteString("## Skills\n\n")
	builder.WriteString(
		"A skill is a reusable set of task-specific instructions stored in a " +
			"`SKILL.md` file. The list below is the complete set of skills " +
			"available in this session; each entry is a name and a one-line " +
			"description. It is a summary only: no instructions are loaded yet, " +
			"so do not infer or follow a skill until it has been loaded.\n\n",
	)

	remaining := maxCatalogBytes - builder.Len()
	for _, skill := range c.skills {
		line := fmt.Sprintf(
			"- `%s`: %s\n",
			skill.Name,
			formatDescription(skill.Description),
		)
		if len(line) > remaining {
			builder.WriteString(
				"- [remaining skills omitted because of the size limit]\n",
			)
			break
		}
		builder.WriteString(line)
		remaining -= len(line)
	}

	builder.WriteString(
		"\nWhen the user names a skill with `/name` or in plain text, or the task " +
			"clearly matches a skill description above, call the `skill` tool with " +
			"the exact skill name before taking other task actions. The tool returns the full " +
			"instructions and the skill's base directory: resolve relative paths " +
			"in those instructions against that directory, and load only the " +
			"resources the task actually needs. If a named skill is not listed, " +
			"say so briefly and continue with the best fallback.\n",
	)
	return builder.String()
}

// formatDescription 把说明折叠成单行并限制长度。
func formatDescription(description string) string {
	fields := strings.Fields(description)
	line := strings.Join(fields, " ")
	runes := []rune(line)
	if len(runes) <= maxDescriptionLength {
		return line
	}
	return strings.TrimRight(string(runes[:maxDescriptionLength]), " ") + "…"
}
