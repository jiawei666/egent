package guardrail

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// testBudget 是每个包允许的测试函数数量基线，必须与现状相等。
//
// 测试要节制：一个新行为优先把断言并进已有用例，而不是每层、每个字段各加一个。
// 基线是现状快照，改测试就同步这一行，让「多写测试」成为一次显式决定而不是顺手为之。
var testBudget = map[string]int{
	"application":                      3,
	"application/agent":                3,
	"config":                           1,
	"domain/agent/collaboration":       1,
	"domain/agent/loop":                3,
	"domain/agent/model":               2,
	"domain/agent/session":             7,
	"domain/agent/tool":                1,
	"domain/agent/turn":                12,
	"domain/conversation/history":      4,
	"domain/conversation/modelcontext": 2,
	"entry/bridge":                     5,
	"entry/cli":                        2,
	"entry/mobile":                     4,
	"entry/client":                     2,
	"entry/tui":                        5,
	"guardrail":                        5,
	"infrastructure/skills":            1,
	"infrastructure/sqlite":            1,
	"kernel":                           2,
	"pkg/skillmention":                 1,
	"server":                           2,
}

// Test测试数量等于基线 让"每个小改动顺手加个单测"必须改这张表才能提交。
func Test测试数量等于基线(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	counts, err := countTestFuncs(root)
	if err != nil {
		t.Fatal(err)
	}
	for pkg, count := range counts {
		budget, ok := testBudget[pkg]
		switch {
		case !ok:
			t.Errorf(
				"包 %s 有 %d 个测试函数但不在基线里：把断言并进已有用例；确需独立成包就在 guardrail/tests_test.go 里登记",
				pkg, count,
			)
		case count > budget:
			t.Errorf(
				"包 %s 有 %d 个测试函数，超过基线 %d：把断言并进已有用例或删掉过时用例；确需增加就先改 guardrail/tests_test.go 的这一行",
				pkg, count, budget,
			)
		case count < budget:
			t.Errorf(
				"包 %s 现有 %d 个测试函数，少于基线 %d：请把 guardrail/tests_test.go 的这一行同步下调",
				pkg, count, budget,
			)
		}
	}
	for pkg := range testBudget {
		if counts[pkg] == 0 {
			t.Errorf("基线里的 %s 已经没有测试函数：请删掉 guardrail/tests_test.go 的这一行", pkg)
		}
	}
}

// countTestFuncs 统计每个包声明的测试函数数量，包名是相对仓库根的目录。
func countTestFuncs(root string) (map[string]int, error) {
	paths, err := walkFiles(root, "_test.go")
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	fset := token.NewFileSet()
	for _, path := range paths {
		parsed, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("guardrail: parse %s: %w", path, err)
		}
		count := 0
		for _, decl := range parsed.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if ok && function.Recv == nil && strings.HasPrefix(function.Name.Name, "Test") {
				count++
			}
		}
		if count == 0 {
			continue
		}
		relative, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return nil, fmt.Errorf("guardrail: relative path of %s: %w", path, err)
		}
		counts[filepath.ToSlash(relative)] += count
	}
	return counts, nil
}
