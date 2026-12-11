package guardrail

import (
	"strings"
	"testing"
)

// layeringRule 描述一条按层判定的依赖约束。
//
// 它和逐包枚举的区别：新增一个实现包不需要在这里加一条，只要它落在
// adapters/ 下就自动受约束。
type layeringRule struct {
	// layer 是受约束的层（相对模块根的目录名）。
	layer string
	// forbidden 是这一层不许依赖的层前缀。
	forbidden []string
	// why 说明这条层边界的用途，失败时直接展示给改动者。
	why string
}

// layeringRules 是 AGENTS.md「分层」一节的可执行版本。
//
// 依赖方向只有一条：外成层可以依赖内层，内层不许回头依赖外层。
// 目录顺序即层次：domain/config/pkg 是叶子，core 是执行层，adapters 是实现层，
// contract 是消费侧契约，app 是唯一装配点，entry/ui 是外层。
var layeringRules = []layeringRule{
	{
		layer:     "domain",
		forbidden: []string{"core", "adapters", "contract", "app", "entry", "ui", "prompts", "skills"},
		why:       "domain 是领域模型与接口，必须与 SDK、数据库、界面、编排都无关",
	},
	{
		layer:     "config",
		forbidden: []string{"core", "adapters", "contract", "app", "entry", "ui", "domain", "prompts", "skills"},
		why:       "config 是叶子：配置只描述自己，不引用任何内层或外层包",
	},
	{
		layer:     "pkg",
		forbidden: []string{"core", "adapters", "contract", "app", "entry", "ui", "domain", "config", "prompts", "skills"},
		why:       "pkg 是叶子：通用辅助不许反向依赖任何有业务含义的包",
	},
	{
		layer:     "core",
		forbidden: []string{"adapters", "contract", "app", "entry", "ui"},
		why:       "核心执行层只通过领域接口访问模型、工具和仓储，层内可以互相依赖",
	},
	{
		layer:     "adapters",
		forbidden: []string{"contract", "app", "entry", "ui"},
		why:       "实现包只依赖内层接口；跨实现互相调用说明其中一个其实是核心",
	},
	{
		layer:     "contract",
		forbidden: []string{"adapters", "app", "entry", "ui"},
		why:       "消费侧契约只引用领域类型与核心的公开类型，不含任何实现",
	},
	{
		layer:     "ui",
		forbidden: []string{"adapters", "app", "entry", "config"},
		why:       "界面只消费契约与核心接口；装配和启动归 app 与 entry",
	},
	{
		layer:     "entry",
		forbidden: []string{"adapters", "contract", "ui"},
		why:       "入口负责装配后启动，不直接使用实现包、不反向依赖界面",
	},
}

// externalOwners 限定第三方依赖只能出现在负责适配它的包里。
var externalOwners = map[string]string{
	"github.com/openai/openai-go":            "adapters/llm",
	"github.com/anthropics/anthropic-sdk-go": "adapters/llm",
	"gorm.io/":                               "adapters/storage/",
	"go.opentelemetry.io/":                   "adapters/observability",
	"github.com/charmbracelet/":              "ui/tui",
	"github.com/modelcontextprotocol/go-sdk": "adapters/mcp",
	"github.com/hexops/gotextdiff":           "adapters/tools",
}

// adapterIndependence 要求 adapters/ 下的实现包之间互不依赖。
var adapterIndependence = "adapters"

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
		to := relativePackage(edge.To)

		for _, rule := range layeringRules {
			if !hasPrefix(from, rule.layer) {
				continue
			}
			// 层内的依赖不算越层：core/agent 依赖 core/contextmgr 是允许的。
			if hasPrefix(to, rule.layer) {
				continue
			}
			for _, forbidden := range rule.forbidden {
				if !hasPrefix(to, forbidden) {
					continue
				}
				t.Errorf("%s 依赖 %s：%s", from, to, rule.why)
			}
		}

		// 实现包之间互不依赖：两个实现互相调用，说明其中一个其实是核心。
		if hasPrefix(from, adapterIndependence) &&
			hasPrefix(to, adapterIndependence) &&
			implementation(from) != implementation(to) {
			t.Errorf("%s 依赖 %s：实现包之间不许互相依赖", from, to)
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

// implementation 返回实现包标识：adapters/ 下第一段子目录名。
//
// 例如 adapters/llm 与 adapters/llm/openai 同属 llm 实现，
// adapters/storage/sqlite/repository 属于 storage 实现。
func implementation(path string) string {
	rest := strings.TrimPrefix(path, adapterIndependence+"/")
	parts := strings.SplitN(rest, "/", 2)
	return parts[0]
}
