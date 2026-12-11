package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWorkspaceResolution 验证「向上找仓库根、再列根到起始目录的每一层」这条链。
//
// 这两步是同一个能力的两个阶段：解析仓库根是为了按项目聚合，列出目录链是为了
// 逐层找技能目录。五段是链上的五种输入：正常嵌套、没有标记、根等于起始、根不在
// 祖先链上、根为空。拆成五个测试时，「找不到根就退化成只有起始目录」这条兜底
// 规则只在两个用例里各出现一次，看不出它是同一个退化行为的两种触发方式。
func TestWorkspaceResolution(t *testing.T) {
	// 第一段：从嵌套目录向上找到带 .git 的仓库根。
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create repository marker: %v", err)
	}
	nested := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("create nested directory: %v", err)
	}

	found, err := RepositoryRoot(nested)
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	expected, err := filepath.EvalSymlinks(root)
	if err != nil {
		expected = root
	}
	if found != root && found != expected {
		t.Fatalf("unexpected root: %s", found)
	}

	// 第二段：不在仓库内时仓库根为空。
	if found, err := RepositoryRoot(t.TempDir()); err != nil || found != "" {
		t.Fatalf("RepositoryRoot() = %q, %v, want empty root and no error", found, err)
	}

	// 第三段：正常嵌套时返回根到起始的逐层列表。
	directories, err := Directories(root, nested)
	if err != nil {
		t.Fatalf("resolve directories: %v", err)
	}
	want := []string{
		root,
		filepath.Join(root, "a"),
		filepath.Join(root, "a", "b"),
	}
	if strings.Join(directories, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected directories: %v", directories)
	}

	// 第四段：根就是起始目录时只返回一层。
	directories, err = Directories(root, root)
	if err != nil {
		t.Fatalf("resolve directories: %v", err)
	}
	if len(directories) != 1 || directories[0] != root {
		t.Fatalf("unexpected directories: %v", directories)
	}

	// 第五段：根不在祖先链上、或根为空时，都退化成只返回起始目录。
	outside := t.TempDir()
	for _, root := range []string{outside, ""} {
		directories, err = Directories(root, nested)
		if err != nil {
			t.Fatalf("resolve directories with root %q: %v", root, err)
		}
		if len(directories) != 1 || directories[0] != nested {
			t.Fatalf("unexpected directories for root %q: %v", root, directories)
		}
	}
}
