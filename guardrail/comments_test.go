package guardrail

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode"
)

// containsHan 判断一段注释里是否出现汉字，用来落实「注释统一用中文」。
func containsHan(text string) bool {
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// documented 判断声明是否带有中文注释；没有注释或注释全英文都算缺失。
func documented(doc *ast.CommentGroup) bool {
	return doc != nil && containsHan(doc.Text())
}

// declName 返回声明里的展示名称，用来在失败信息里定位。
func declName(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// collectCommentViolations 收集缺少中文注释的包说明与声明。
//
// 规则对应原先写在 AGENTS.md 里的两条：每个包要有包说明，每个包级声明（含结构体
// 字段、未导出标识符和测试辅助函数）要有中文注释；`main`、`init`、`_` 与 Go 工具
// 指令不受约束。
func collectCommentViolations(root string) ([]string, error) {
	paths, err := walkFiles(root, ".go")
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	packageDocumented := make(map[string]bool)
	filesByPackage := make(map[string][]string)
	var violations []string

	for _, path := range paths {
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("guardrail: parse %s: %w", path, err)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return nil, fmt.Errorf("guardrail: relativize %s: %w", path, err)
		}
		directory := filepath.Dir(relative)
		filesByPackage[directory] = append(filesByPackage[directory], relative)
		if documented(file.Doc) {
			packageDocumented[directory] = true
		}

		for _, decl := range file.Decls {
			switch typed := decl.(type) {
			case *ast.FuncDecl:
				name := typed.Name.Name
				if name == "_" || name == "init" || name == "main" {
					continue
				}
				if !documented(typed.Doc) {
					violations = append(violations, fmt.Sprintf("%s: 函数 %s 缺少中文注释", relative, name))
				}
			case *ast.GenDecl:
				for _, spec := range typed.Specs {
					switch item := spec.(type) {
					case *ast.TypeSpec:
						doc := item.Doc
						if doc == nil {
							doc = typed.Doc
						}
						if !documented(doc) {
							violations = append(violations, fmt.Sprintf("%s: 类型 %s 缺少中文注释", relative, item.Name.Name))
						}
						structType, ok := item.Type.(*ast.StructType)
						if !ok {
							continue
						}
						for _, field := range structType.Fields.List {
							for _, name := range field.Names {
								if name.Name == "_" {
									continue
								}
								if !documented(field.Doc) {
									violations = append(violations, fmt.Sprintf(
										"%s: 字段 %s 缺少中文注释",
										relative, declName(item.Name.Name, name.Name),
									))
								}
							}
						}
					case *ast.ValueSpec:
						doc := item.Doc
						if doc == nil {
							doc = typed.Doc
						}
						for _, name := range item.Names {
							if name.Name == "_" {
								continue
							}
							if !documented(doc) {
								violations = append(violations, fmt.Sprintf(
									"%s: 标识符 %s 缺少中文注释", relative, name.Name,
								))
							}
						}
					}
				}
			}
		}
	}

	directories := make([]string, 0, len(filesByPackage))
	for directory := range filesByPackage {
		directories = append(directories, directory)
	}
	sort.Strings(directories)
	for _, directory := range directories {
		if !packageDocumented[directory] {
			violations = append(violations, fmt.Sprintf("%s: 包说明缺少或不是中文", directory))
		}
	}
	return violations, nil
}

// TestGoCommentsAreChinese 验证每个包和每个包级声明都有中文注释。
func TestGoCommentsAreChinese(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatalf("定位仓库根目录: %v", err)
	}
	violations, err := collectCommentViolations(root)
	if err != nil {
		t.Fatalf("收集注释: %v", err)
	}
	if len(violations) == 0 {
		return
	}
	t.Fatalf("有 %d 处缺少中文注释：\n%s", len(violations), strings.Join(violations, "\n"))
}
