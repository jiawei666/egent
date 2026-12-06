package guardrail

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestSentinelErrorsLiveInPkgErrors 验证可跨包识别的错误哨兵只定义在 pkg/errors。
//
// 「可跨包识别」的判据是导出名以 Err 开头的包级变量：它们一旦出现在别处，调用方
// 就得知道具体包，`errors.Is` 的匹配边界也就不再集中。
func TestSentinelErrorsLiveInPkgErrors(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatalf("定位仓库根目录: %v", err)
	}
	paths, err := walkFiles(root, ".go")
	if err != nil {
		t.Fatalf("遍历 Go 文件: %v", err)
	}

	fset := token.NewFileSet()
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatalf("计算相对路径 %s: %v", path, err)
		}
		if filepath.Dir(relative) == filepath.Join("pkg", "errors") {
			continue
		}

		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s: %v", relative, err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			decl, ok := node.(*ast.GenDecl)
			if !ok || decl.Tok != token.VAR {
				return true
			}
			for _, spec := range decl.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, name := range value.Names {
					if ast.IsExported(name.Name) && strings.HasPrefix(name.Name, "Err") {
						t.Errorf("%s: 哨兵错误 %s 应该放在 pkg/errors", relative, name.Name)
					}
				}
			}
			return true
		})
	}
}
