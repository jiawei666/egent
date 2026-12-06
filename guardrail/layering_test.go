package guardrail

import (
	"strings"
	"testing"
)

// layeringRule 描述一条依赖方向的硬约束：某个包的代码不许直接依赖某些包。
type layeringRule struct {
	// pkg 是受约束的包（模块内相对路径，`""` 表示模块根包）。
	pkg string
	// forbidden 是禁止出现的依赖前缀。
	forbidden []string
	// why 说明这条边界的用途，失败时直接展示给改动者。
	why string
}

// layeringRules 是 AGENTS.md「依赖方向」一节的可执行版本。
var layeringRules = []layeringRule{
	{
		pkg:       "domain",
		forbidden: []string{modulePath + "/agent", modulePath + "/runtime", modulePath + "/llm", modulePath + "/tools", modulePath + "/storage", modulePath + "/observability", modulePath + "/ui", modulePath + "/app", modulePath + "/mcp", modulePath + "/skills", modulePath + "/prompts"},
		why:       "domain 是领域模型与接口，必须与 SDK、数据库、UI 无关",
	},
	{
		pkg:       "agent",
		forbidden: []string{modulePath + "/llm", modulePath + "/tools", modulePath + "/storage", modulePath + "/observability", modulePath + "/ui", modulePath + "/app", modulePath + "/mcp", "github.com/openai/openai-go", "github.com/anthropics/anthropic-sdk-go", "gorm.io/", "go.opentelemetry.io/", "github.com/charmbracelet/"},
		why:       "核心执行层只通过领域接口访问模型、工具和仓储",
	},
	{
		pkg:       "runtime",
		forbidden: []string{modulePath + "/llm", modulePath + "/tools", modulePath + "/storage", modulePath + "/ui", modulePath + "/mcp", "github.com/openai/openai-go", "github.com/anthropics/anthropic-sdk-go", "gorm.io/", "go.opentelemetry.io/", "github.com/charmbracelet/"},
		why:       "Runtime 编排 Agent，不直接引入提供商 SDK、存储实现或终端 UI",
	},
	{
		pkg:       "contextmgr",
		forbidden: []string{modulePath + "/storage", modulePath + "/llm", modulePath + "/tools", modulePath + "/observability", modulePath + "/ui"},
		why:       "上下文管理只看调用方传入的消息列表，不依赖仓储",
	},
	{
		pkg:       "tools",
		forbidden: []string{modulePath + "/runtime", modulePath + "/agent", modulePath + "/llm", modulePath + "/ui"},
		why:       "依赖 Runtime 的子 Agent 工具放在 runtime/subagent.go，通用工具不反向依赖编排层",
	},
	{
		pkg:       "prompts",
		forbidden: []string{modulePath + "/domain", modulePath + "/agent", modulePath + "/runtime", modulePath + "/llm", modulePath + "/tools", modulePath + "/storage", modulePath + "/observability", modulePath + "/ui", modulePath + "/mcp", modulePath + "/skills"},
		why:       "提示词构建只依赖标准库与 pkg 辅助包",
	},
	{
		pkg:       "skills",
		forbidden: []string{modulePath + "/agent", modulePath + "/runtime", modulePath + "/llm", modulePath + "/tools", modulePath + "/storage", modulePath + "/observability", modulePath + "/ui", modulePath + "/mcp"},
		why:       "技能发现只依赖标准库和 domain",
	},
	{
		pkg:       "ui/tui",
		forbidden: []string{modulePath + "/agent", modulePath + "/llm", modulePath + "/tools", modulePath + "/storage", modulePath + "/observability", modulePath + "/app", modulePath + "/cli", modulePath + "/mcp", modulePath + "/config"},
		why:       "终端界面只消费 Runtime/领域接口，另可读 skills 的只读清单",
	},
	{
		pkg:       "ui/headless",
		forbidden: []string{modulePath + "/agent", modulePath + "/llm", modulePath + "/tools", modulePath + "/storage", modulePath + "/observability", modulePath + "/ui/tui", modulePath + "/mcp", modulePath + "/skills", modulePath + "/prompts", modulePath + "/cli"},
		why:       "无头入口只依赖 app、config、domain 和 runtime",
	},
}

// externalOwners 限定第三方依赖只能出现在负责适配它的包里。
var externalOwners = map[string]string{
	"github.com/openai/openai-go":            "llm",
	"github.com/anthropics/anthropic-sdk-go": "llm",
	"gorm.io/":                               "storage/",
	"go.opentelemetry.io/":                   "observability",
	"github.com/charmbracelet/":              "ui/tui",
	"github.com/modelcontextprotocol/go-sdk": "mcp",
	"github.com/hexops/gotextdiff":           "tools",
}

// TestImportLayering 验证包的依赖方向没有被越层。
func TestImportLayering(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatalf("定位仓库根目录: %v", err)
	}
	edges, err := listImports(root)
	if err != nil {
		t.Fatalf("读取依赖: %v", err)
	}

	for _, edge := range edges {
		from := relativePackage(edge.From)
		for _, rule := range layeringRules {
			if !hasPrefix(from, rule.pkg) {
				continue
			}
			for _, forbidden := range rule.forbidden {
				if !strings.HasPrefix(edge.To, forbidden) {
					continue
				}
				t.Errorf("%s 依赖 %s：%s", from, relativePackage(edge.To), rule.why)
			}
		}
		for owner, prefix := range externalOwners {
			if !strings.HasPrefix(edge.To, owner) {
				continue
			}
			if !hasPrefix(from, strings.TrimSuffix(prefix, "/")) {
				t.Errorf("%s 依赖 %s：第三方适配代码只允许出现在 %s 包", from, edge.To, prefix)
			}
		}
	}
}
