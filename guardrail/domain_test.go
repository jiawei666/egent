package guardrail

import (
	"strings"
	"testing"
)

func Test领域依赖方向(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	edges, err := listImports(root)
	if err != nil {
		t.Fatal(err)
	}
	// 智能体消费对话历史与模型上下文，对话模型不依赖执行策略。
	// 对话子域内部：message 没有依赖，history 与 modelcontext 建立在它之上。
	// 智能体子域内部按 session → tool/model → turn → loop 单向依赖，
	// collaboration 只读轮次状态与消息来源。
	allowed := map[string]map[string]bool{
		"domain/conversation/message":      {},
		"domain/conversation/modelcontext": {"domain/conversation/message": true},
		"domain/conversation/history": {
			"domain/conversation/message":      true,
			"domain/conversation/modelcontext": true,
		},
		"domain/agent/tool": {
			"domain/conversation/message": true,
		},
		"domain/agent/model": {
			"domain/agent/tool":                true,
			"domain/conversation/message":      true,
			"domain/conversation/modelcontext": true,
		},
		"domain/agent/session": {
			"domain/conversation/message":      true,
			"domain/conversation/modelcontext": true,
		},
		"domain/agent/turn": {
			"domain/agent/model":               true,
			"domain/agent/session":             true,
			"domain/agent/tool":                true,
			"domain/conversation/message":      true,
			"domain/conversation/modelcontext": true,
		},
		"domain/agent/loop": {
			"domain/agent/model":               true,
			"domain/agent/tool":                true,
			"domain/agent/turn":                true,
			"domain/conversation/message":      true,
			"domain/conversation/modelcontext": true,
		},
		"domain/agent/collaboration": {
			"domain/agent/turn":           true,
			"domain/conversation/message": true,
		},
	}
	for _, edge := range edges {
		from, to := relativePackage(edge.From), relativePackage(edge.To)
		if !hasPrefix(from, "domain") {
			continue
		}
		if _, ok := allowed[from]; !ok {
			t.Errorf("未登记领域包 %s", from)
			continue
		}
		if strings.HasPrefix(edge.To, modulePath+"/") && !allowed[from][to] && !hasPrefix(to, "pkg") {
			t.Errorf("不允许的领域依赖 %s -> %s", from, to)
		}
	}
}
