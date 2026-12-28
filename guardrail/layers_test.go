package guardrail

import (
	"strings"
	"testing"
)

// layerOf 返回包所属的层，用于分层依赖检查。
func layerOf(pkg string) string {
	switch {
	case pkg == "" || pkg == "main" || pkg == "github.com/jiawei666/egent":
		return "main"
	case pkg == "pkg" || strings.HasPrefix(pkg, "pkg/"):
		return "pkg"
	case pkg == "config" || strings.HasPrefix(pkg, "config/"):
		return "config"
	case pkg == "proto" || strings.HasPrefix(pkg, "proto/"):
		return "proto"
	case pkg == "prompts" || strings.HasPrefix(pkg, "prompts/"):
		return "prompts"
	case pkg == "guardrail":
		return "guardrail"
	case pkg == "domain" || strings.HasPrefix(pkg, "domain/"):
		return "domain"
	case pkg == "application" || strings.HasPrefix(pkg, "application/"):
		return "application"
	case pkg == "server" || strings.HasPrefix(pkg, "server/"):
		return "server"
	case pkg == "infrastructure" || strings.HasPrefix(pkg, "infrastructure/"):
		return "infrastructure"
	case pkg == "kernel" || strings.HasPrefix(pkg, "kernel/"):
		return "kernel"
	case pkg == "entry" || strings.HasPrefix(pkg, "entry/"):
		rest := strings.TrimPrefix(strings.TrimPrefix(pkg, "entry"), "/")
		if rest == "" {
			return "entry"
		}
		name := rest
		if index := strings.IndexByte(rest, '/'); index >= 0 {
			name = rest[:index]
		}
		switch name {
		case "client", "tui", "cli", "bridge", "mobile":
			return "entry/" + name
		default:
			return "entry"
		}
	default:
		return ""
	}
}

// Test分层依赖方向 检查分层依赖只能自上而下。
//
// 协议客户端（entry/client、entry/tui、entry/cli）只认 proto 生成的类型与传输，
// 不依赖内核的领域、应用、基础设施或 server；内核装配只发生在 kernel/。
// 层内部的细分依赖由 domain_test.go 与 application_test.go 检查。
func Test分层依赖方向(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	edges, err := listImports(root)
	if err != nil {
		t.Fatal(err)
	}

	allowed := map[string]map[string]bool{
		// 进程入口只选择入口包与内核装配。
		"main": {"entry": true, "entry/client": true, "entry/tui": true, "entry/cli": true, "kernel": true, "pkg": true},
		// 内核进程装配根：装配应用、基础设施并挂载协议服务，是唯一同时看见各层的地方。
		"kernel": {"server": true, "application": true, "domain": true, "infrastructure": true,
			"config": true, "proto": true, "pkg": true, "prompts": true},
		// 协议客户端库：发现/启动内核 + 收发 proto 消息，不认内核内部类型。
		"entry/client": {"proto": true, "config": true, "pkg": true},
		// 终端客户端：只经 entry/client 与 proto 类型使用内核。
		"entry/tui":    {"entry/client": true, "proto": true, "config": true, "pkg": true},
		"entry/mobile": {"entry/client": true, "entry/bridge": true, "config": true},
		"entry/cli":    {"entry/mobile": true, "entry/client": true, "entry/bridge": true, "proto": true, "config": true, "pkg": true},
		// 手机网关只转发协议，不调用内核内部实现。
		"entry/bridge": {},
		// 协议实现层：消费应用用例端口与领域公开类型，不装配、不碰基础设施。
		"server": {"application": true, "domain": true, "proto": true, "pkg": true},
		// 应用用例与领域：只用自身与领域公开能力。
		"application": {"application": true, "domain": true, "pkg": true},
		"domain":      {"domain": true, "pkg": true},
		// 基础设施：实现领域端口与应用调用端口，可读配置。
		"infrastructure": {"infrastructure": true, "application": true, "domain": true, "config": true, "pkg": true},
		// 提示词资产只依赖工作区上下文。
		"prompts":   {"prompts": true, "infrastructure": true, "pkg": true},
		"proto":     {"proto": true},
		"config":    {"config": true, "pkg": true},
		"pkg":       {"pkg": true},
		"guardrail": {},
	}

	for _, edge := range edges {
		if !strings.HasPrefix(edge.To, modulePath+"/") {
			continue
		}
		from := relativePackage(edge.From)
		to := relativePackage(edge.To)
		fromLayer, toLayer := layerOf(from), layerOf(to)
		if fromLayer == "" {
			t.Errorf("未登记分层 %s", from)
			continue
		}
		if toLayer == "" {
			t.Errorf("未登记分层 %s", to)
			continue
		}
		rules, ok := allowed[fromLayer]
		if !ok {
			t.Errorf("未登记分层 %s", fromLayer)
			continue
		}
		if !rules[toLayer] {
			t.Errorf("不允许的依赖 %s (%s) -> %s (%s)", from, fromLayer, to, toLayer)
		}
	}
}

// Test协议客户端不依赖内核 是分层表里最容易被误改的一条，单独点名给出可读报错。
func Test协议客户端不依赖内核(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	edges, err := listImports(root)
	if err != nil {
		t.Fatal(err)
	}
	clients := map[string]bool{"entry/client": true, "entry/tui": true, "entry/cli": true, "entry/bridge": true}
	for _, edge := range edges {
		if !strings.HasPrefix(edge.To, modulePath+"/") {
			continue
		}
		from := relativePackage(edge.From)
		layer := layerOf(from)
		if !clients[layer] {
			continue
		}
		to := relativePackage(edge.To)
		switch layerOf(to) {
		case "domain", "application", "infrastructure", "server", "prompts":
			t.Errorf("协议客户端不得依赖内核：%s -> %s", from, to)
		}
	}
}
