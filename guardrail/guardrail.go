// Package guardrail 把仓库的机械约定变成可执行的检查。
//
// 这里的用例只回答「结构有没有走样」，不判断实现好坏：注释是否中文、依赖方向
// 是否越层、迁移是否只走 Goose、跨包错误哨兵是否集中、代码是否 gofmt。凡是能
// 这样断言的规则，都不再写进 AGENTS.md —— 文档只留自动化检查挡不住的判断。
package guardrail

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// modulePath 是本模块的导入路径前缀，用于判断内部依赖。
const modulePath = "github.com/jiawei666/egent"

// repoRoot 返回仓库根目录（本包目录的上一级）。
func repoRoot() (string, error) {
	directory, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("guardrail: get working directory: %w", err)
	}
	root := filepath.Dir(directory)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return "", fmt.Errorf("guardrail: locate go.mod above %s: %w", directory, err)
	}
	return root, nil
}

// walkFiles 遍历仓库内的文件，跳过版本库目录与构建产物目录。
func walkFiles(root, suffix string) ([]string, error) {
	var paths []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		name := info.Name()
		if info.IsDir() {
			switch name {
			case ".git", "node_modules", ".runs", "log":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, suffix) {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("guardrail: walk %s: %w", root, err)
	}
	sort.Strings(paths)
	return paths, nil
}

// importEdge 描述一个包对另一个包的直接依赖。
type importEdge struct {
	// From 是发起依赖的包导入路径。
	From string
	// To 是被依赖的包导入路径；标准库与第三方依赖保持原样。
	To string
}

// listImports 读取模块内全部包的直接导入关系。
func listImports(root string) ([]importEdge, error) {
	command := exec.Command("go", "list", "-f", `{{.ImportPath}}|{{join .Imports " "}}`, "./...")
	command.Dir = root
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("guardrail: go list: %w", err)
	}

	var edges []importEdge
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line == "" {
			continue
		}
		from, imports, found := strings.Cut(line, "|")
		if !found {
			return nil, fmt.Errorf("guardrail: unexpected go list line %q", line)
		}
		for _, to := range strings.Fields(imports) {
			edges = append(edges, importEdge{From: from, To: to})
		}
	}
	return edges, nil
}

// relativePackage 把完整导入路径裁剪成模块内相对路径。
func relativePackage(path string) string {
	return strings.TrimPrefix(strings.TrimPrefix(path, modulePath), "/")
}

// hasPrefix 判断导入路径是否落在给定包或它的子包下。
func hasPrefix(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}
