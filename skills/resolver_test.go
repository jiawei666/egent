package skills

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// namedRepository 在临时目录里准备一个带 .git 标记的仓库并返回其根目录。
func namedRepository(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create repository marker: %v", err)
	}
	return root
}

// skillNames 返回技能目录中的技能名，便于比较不同目录的差异。
func skillNames(catalog *Catalog) string {
	names := make([]string, 0, len(catalog.List()))
	for _, skill := range catalog.List() {
		names = append(names, skill.Name)
	}
	return strings.Join(names, ",")
}

// TestResolverScopesSkillsToWorkingDirectory 验证技能目录按会话工作目录解析，
// 而不是固定在启动目录。
func TestResolverScopesSkillsToWorkingDirectory(t *testing.T) {
	startRoot := namedRepository(t)
	writeSkill(t, filepath.Join(startRoot, ".agents", "skills", "start-release"), `---
name: start-release
description: Publish from the start directory.
---
Start steps.
`)
	sessionRoot := namedRepository(t)
	writeSkill(t, filepath.Join(sessionRoot, ".agents", "skills", "session-debug"), `---
name: session-debug
description: Debug from the session directory.
---
Session steps.
`)

	resolver := NewResolver(Options{WorkingDirectory: startRoot, HomeDirectory: t.TempDir()})

	if names := skillNames(resolver.Catalog("")); names != "start-release" {
		t.Fatalf("default directory skills = %q, want start-release", names)
	}
	if names := skillNames(resolver.Catalog(sessionRoot)); names != "session-debug" {
		t.Fatalf("session directory skills = %q, want session-debug", names)
	}
}

// TestResolverCachesPerDirectory 验证同一目录只扫描一次，写法差异归一到同一结果。
func TestResolverCachesPerDirectory(t *testing.T) {
	root := namedRepository(t)
	resolver := NewResolver(Options{WorkingDirectory: root, HomeDirectory: t.TempDir()})

	first := resolver.Catalog(root)
	if first == nil {
		t.Fatal("catalog is nil")
	}
	if cached := resolver.Catalog(root); cached != first {
		t.Fatal("second lookup must reuse the cached catalog")
	}
	if cleaned := resolver.Catalog(filepath.Join(root, ".")); cleaned != first {
		t.Fatal("dirty path must map to the same catalog")
	}
	if fallback := resolver.Catalog(""); fallback != first {
		t.Fatal("empty directory must fall back to the default directory")
	}
}

// TestResolverWithoutDirectoryReturnsEmptyCatalog 验证缺省目录缺失时返回空目录
// 而不是让调用方处理错误。
func TestResolverWithoutDirectoryReturnsEmptyCatalog(t *testing.T) {
	resolver := NewResolver(Options{HomeDirectory: t.TempDir()})
	catalog := resolver.Catalog("")
	if catalog == nil {
		t.Fatal("catalog must not be nil")
	}
	if !catalog.Empty() {
		t.Fatalf("expected empty catalog, got %q", skillNames(catalog))
	}
	var nilResolver *Resolver
	if nilResolver.Catalog("") != nil {
		t.Fatal("nil resolver must return nil catalog")
	}
}

// TestToolExecuteUsesSessionWorkingDirectory 验证 skill 工具按会话工作目录
// 加载正文，启动目录的技能不会串到别的会话里。
func TestToolExecuteUsesSessionWorkingDirectory(t *testing.T) {
	startRoot := namedRepository(t)
	writeSkill(t, filepath.Join(startRoot, ".agents", "skills", "start-release"), `---
name: start-release
description: Publish from the start directory.
---
Start steps.
`)
	sessionRoot := namedRepository(t)
	writeSkill(t, filepath.Join(sessionRoot, ".agents", "skills", "session-debug"), `---
name: session-debug
description: Debug from the session directory.
---
Session steps.
`)

	tool := NewTool(NewResolver(Options{
		WorkingDirectory: startRoot,
		HomeDirectory:    t.TempDir(),
	}))
	execution := domain.ToolExecutionContext{WorkingDirectory: sessionRoot}

	loaded := tool.Execute(
		context.Background(),
		execution,
		json.RawMessage(`{"name":"session-debug"}`),
	)
	if loaded.IsError {
		t.Fatalf("unexpected error: %s", loaded.Content)
	}
	for _, want := range []string{"Session steps.", filepath.Join(sessionRoot, ".agents", "skills", "session-debug")} {
		if !strings.Contains(loaded.Content, want) {
			t.Fatalf("result missing %q:\n%s", want, loaded.Content)
		}
	}

	foreign := tool.Execute(
		context.Background(),
		execution,
		json.RawMessage(`{"name":"start-release"}`),
	)
	if !foreign.IsError {
		t.Fatalf("start directory skill must not load in the session directory")
	}
	if !strings.Contains(foreign.Content, "session-debug") {
		t.Fatalf("available skills must come from the session directory: %s", foreign.Content)
	}
}
