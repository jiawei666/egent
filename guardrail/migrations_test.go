package guardrail

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// migrationMarker 是 Goose 迁移文件必须包含的 Up/Down 分界标记。
var migrationMarker = []string{"-- +goose Up", "-- +goose Down"}

// migrationForbidden 是迁移里禁止出现的结构：对象依赖由应用层显式处理。
var migrationForbidden = []string{
	"FOREIGN KEY",
	"ON DELETE CASCADE",
	"ON UPDATE CASCADE",
	"REFERENCES",
}

// migrationVersion 匹配迁移文件名开头的版本号。
var migrationVersion = regexp.MustCompile(`^(\d+)_.+\.sql$`)

// TestMigrationsUseGooseOnly 验证表结构只通过 Goose SQL 迁移维护。
//
// 这条规则原来写在 AGENTS.md 里，属于纯机械约束：版本号连续、Up/Down 成对、
// 不使用外键与级联、代码里不出现 AutoMigrate。
func TestMigrationsUseGooseOnly(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatalf("定位仓库根目录: %v", err)
	}

	goFiles, err := walkFiles(root, ".go")
	if err != nil {
		t.Fatalf("遍历 Go 文件: %v", err)
	}
	fset := token.NewFileSet()
	for _, path := range goFiles {
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			t.Fatalf("解析 %s: %v", path, parseErr)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "AutoMigrate" {
				return true
			}
			relative, relErr := filepath.Rel(root, path)
			if relErr != nil {
				relative = path
			}
			t.Errorf("%s 调用了 AutoMigrate：表结构只能通过 Goose 迁移变更", relative)
			return false
		})
	}

	migrationDir := filepath.Join(root, "adapters", "storage", "sqlite", "migration", "migrations")
	entries, err := os.ReadDir(migrationDir)
	if err != nil {
		t.Fatalf("读取迁移目录: %v", err)
	}

	versions := make([]int, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		match := migrationVersion.FindStringSubmatch(entry.Name())
		if match == nil {
			t.Errorf("迁移文件名 %s 必须以递增版本号开头，例如 00013_add_table.sql", entry.Name())
			continue
		}
		version, convErr := strconv.Atoi(match[1])
		if convErr != nil {
			t.Errorf("迁移版本号无法解析: %s", entry.Name())
			continue
		}
		versions = append(versions, version)

		data, err := os.ReadFile(filepath.Join(migrationDir, entry.Name()))
		if err != nil {
			t.Fatalf("读取迁移 %s: %v", entry.Name(), err)
		}
		content := string(data)
		for _, marker := range migrationMarker {
			if !strings.Contains(content, marker) {
				t.Errorf("迁移 %s 缺少 %q，Up/Down 必须成对维护", entry.Name(), marker)
			}
		}
		upper := strings.ToUpper(content)
		for _, forbidden := range migrationForbidden {
			if strings.Contains(upper, forbidden) {
				t.Errorf("迁移 %s 出现 %q：所有表都不使用外键或级联删除", entry.Name(), forbidden)
			}
		}
	}

	for index, version := range versions {
		if version != index+1 {
			t.Errorf("迁移版本号不连续：第 %d 个文件是 %05d", index+1, version)
		}
	}
}

// TestOnlySQLMigrationsChangeSchema 验证迁移目录只放 SQL 文件。
func TestOnlySQLMigrationsChangeSchema(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatalf("定位仓库根目录: %v", err)
	}
	migrationDir := filepath.Join(root, "adapters", "storage", "sqlite", "migration", "migrations")
	entries, err := os.ReadDir(migrationDir)
	if err != nil {
		t.Fatalf("读取迁移目录: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Errorf("迁移目录里不应该出现子目录: %s", entry.Name())
			continue
		}
		if !strings.HasSuffix(entry.Name(), ".sql") {
			t.Errorf("迁移目录里只放 SQL 文件，发现 %s", fmt.Sprintf("%s", entry.Name()))
		}
	}
}
