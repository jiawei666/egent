package guardrail

import (
	"strings"
	"testing"
)

func Test应用层包依赖方向(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	edges, err := listImports(root)
	if err != nil {
		t.Fatal(err)
	}
	// 六个用例包共享 runtime 的运行时状态，彼此只能向下依赖：
	// collaboration → turns → {sessions, events, goals}，modelcontext → sessions。
	// 根包 application 只做装配，可以引用全部用例包。目标与轮次互相需要的地方
	// 用端口注入（goals.Starter），不引入反向导入。
	allowed := map[string]map[string]bool{
		"application/collaboration": {
			"application/runtime":  true,
			"application/sessions": true,
			"application/turns":    true,
			"application/tool":     true,
		},
		"application/turns": {
			"application/agent":    true,
			"application/events":   true,
			"application/goals":    true,
			"application/runtime":  true,
			"application/sessions": true,
		},
		"application/modelcontext": {
			"application/runtime":  true,
			"application/sessions": true,
		},
		"application/sessions": {
			"application/agent":   true,
			"application/runtime": true,
			"application/tool":    true,
		},
		"application/events":  {"application/runtime": true},
		"application/goals":   {"application/runtime": true},
		"application/runtime": {"application/agent": true, "application/tool": true},
		"application/agent":   {"application/model": true, "application/tool": true},
		"application/model":   {},
		"application/tool":    {},
	}
	for _, edge := range edges {
		from, to := relativePackage(edge.From), relativePackage(edge.To)
		if !hasPrefix(from, "application") || !strings.HasPrefix(edge.To, modulePath+"/") {
			continue
		}
		if !hasPrefix(to, "application") && !hasPrefix(to, "domain") && !hasPrefix(to, "pkg") {
			t.Errorf("应用层不得依赖 %s -> %s", from, to)
			continue
		}
		if !hasPrefix(to, "application") {
			continue
		}
		if from == "application" {
			continue
		}
		rules, ok := allowed[from]
		if !ok {
			t.Errorf("未登记应用层包 %s", from)
			continue
		}
		if !rules[to] {
			t.Errorf("不允许的应用依赖 %s -> %s", from, to)
		}
	}
}
