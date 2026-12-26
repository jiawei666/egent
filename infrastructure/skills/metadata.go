package skills

// SkillSource 标识技能来自哪一层技能根目录。
type SkillSource string

const (
	// SkillSourceProject 表示技能来自工作区目录内的 .agents/skills。
	SkillSourceProject SkillSource = "project"
	// SkillSourceUser 表示技能来自用户主目录的 .agents/skills。
	SkillSourceUser SkillSource = "user"
)

// Skill 是一个已发现的技能定义。
type Skill struct {
	// Name 是 frontmatter 声明的技能名称。
	Name string
	// Description 是 frontmatter 声明的技能用途说明。
	Description string
	// Path 是 SKILL.md 的绝对路径。
	Path string
	// Directory 是技能所在目录，也是正文相对路径的基准目录。
	Directory string
	// Source 标识技能来源层级。
	Source SkillSource
}
