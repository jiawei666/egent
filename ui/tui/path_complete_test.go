package tui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCompleteDirectoryPathAppendsSlash 验证唯一命中时补全名字并追加斜杠。
func TestCompleteDirectoryPathAppendsSlash(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "project"), 0o755); err != nil {
		t.Fatalf("mkdir error = %v", err)
	}

	completed, ok := completeDirectoryPath(filepath.Join(root, "pro"))
	if !ok {
		t.Fatal("completeDirectoryPath() = false, want completion")
	}
	want := filepath.Join(root, "project") + string(os.PathSeparator)
	if completed != want {
		t.Fatalf("completed = %q, want %q", completed, want)
	}
}

// TestCompleteDirectoryPathUsesCommonPrefix 验证多个命中时只补公共前缀。
func TestCompleteDirectoryPathUsesCommonPrefix(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"alpha", "alpine"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("mkdir %s error = %v", name, err)
		}
	}

	completed, ok := completeDirectoryPath(filepath.Join(root, "al"))
	if !ok {
		t.Fatal("completeDirectoryPath() = false, want completion")
	}
	want := filepath.Join(root, "alp")
	if completed != want {
		t.Fatalf("completed = %q, want common prefix %q", completed, want)
	}
}

// TestCompleteDirectoryPathIgnoresFilesAndMissing 验证只补目录，且无命中时保持不变。
func TestCompleteDirectoryPathIgnoresFilesAndMissing(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write file error = %v", err)
	}

	input := filepath.Join(root, "not")
	if completed, ok := completeDirectoryPath(input); ok || completed != input {
		t.Fatalf("completed = %q ok = %v, want unchanged", completed, ok)
	}
	input = filepath.Join(root, "notes")
	if completed, ok := completeDirectoryPath(input); ok || completed != input {
		t.Fatalf("completed = %q ok = %v, want files skipped", completed, ok)
	}
}

// TestCompleteDirectoryPathKeepsTildePrefix 验证补全结果保留 ~ 前缀。
func TestCompleteDirectoryPathKeepsTildePrefix(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory")
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Skipf("read home directory: %v", err)
	}
	var name string
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != "." && entry.Name() != ".." {
			name = entry.Name()
			break
		}
	}
	if name == "" {
		t.Skip("home directory has no subdirectory")
	}

	completed, ok := completeDirectoryPath("~/" + name[:1])
	if !ok {
		t.Skip("prefix matched no single directory")
	}
	if want := "~/"; len(completed) <= len(want) || completed[:len(want)] != want {
		t.Fatalf("completed = %q, want ~/ prefix kept", completed)
	}
}
