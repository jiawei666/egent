package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRepositoryRootFindsGitMarker 验证从嵌套目录向上找到仓库根目录。
func TestRepositoryRootFindsGitMarker(t *testing.T) {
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
}

// TestRepositoryRootWithoutMarker 验证不在仓库内时返回空字符串。
func TestRepositoryRootWithoutMarker(t *testing.T) {
	root := t.TempDir()
	found, err := RepositoryRoot(root)
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	if found != "" {
		t.Fatalf("unexpected root: %s", found)
	}
}

// TestDirectoriesReturnsAncestorChain 验证返回根目录到起始目录的逐层列表。
func TestDirectoriesReturnsAncestorChain(t *testing.T) {
	root := t.TempDir()
	start := filepath.Join(root, "a", "b")
	directories, err := Directories(root, start)
	if err != nil {
		t.Fatalf("resolve directories: %v", err)
	}
	expected := []string{
		root,
		filepath.Join(root, "a"),
		filepath.Join(root, "a", "b"),
	}
	if strings.Join(directories, ",") != strings.Join(expected, ",") {
		t.Fatalf("unexpected directories: %v", directories)
	}
}

// TestDirectoriesHandlesRootEqualToStart 验证根目录就是起始目录时只返回一层。
func TestDirectoriesHandlesRootEqualToStart(t *testing.T) {
	root := t.TempDir()
	directories, err := Directories(root, root)
	if err != nil {
		t.Fatalf("resolve directories: %v", err)
	}
	if len(directories) != 1 || directories[0] != root {
		t.Fatalf("unexpected directories: %v", directories)
	}
}

// TestDirectoriesOutsideRootFallsBackToStart 验证根目录不在祖先链上时只返回起始目录。
func TestDirectoriesOutsideRootFallsBackToStart(t *testing.T) {
	root := t.TempDir()
	start := t.TempDir()
	directories, err := Directories(root, start)
	if err != nil {
		t.Fatalf("resolve directories: %v", err)
	}
	if len(directories) != 1 || directories[0] != start {
		t.Fatalf("unexpected directories: %v", directories)
	}

	directories, err = Directories("", start)
	if err != nil {
		t.Fatalf("resolve directories: %v", err)
	}
	if len(directories) != 1 || directories[0] != start {
		t.Fatalf("unexpected directories: %v", directories)
	}
}
