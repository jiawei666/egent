package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStateRoundTrip 验证选中记录写入后能按原值读回，并保持 0600 权限。
func TestStateRoundTrip(t *testing.T) {
	dir := withConfigDir(t)

	saved, err := LoadState()
	if err != nil {
		t.Fatalf("LoadState() error = %v", err)
	}
	if saved.Model != "" {
		t.Fatalf("Model = %q, want empty before any selection", saved.Model)
	}

	if err := SaveState(State{Model: "  gpt-5-codex  "}); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	loaded, err := LoadState()
	if err != nil {
		t.Fatalf("LoadState() error = %v", err)
	}
	if loaded.Model != "gpt-5-codex" {
		t.Fatalf("Model = %q, want trimmed gpt-5-codex", loaded.Model)
	}

	path := filepath.Join(dir, StateFileName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %v, want 0600", mode)
	}
}

// TestLoadStateRejectsInvalidJSON 验证损坏的状态文件直接报错，而不是静默丢弃。
func TestLoadStateRejectsInvalidJSON(t *testing.T) {
	dir := withConfigDir(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create config dir error = %v", err)
	}
	path := filepath.Join(dir, StateFileName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatalf("write state file error = %v", err)
	}

	if _, err := LoadState(); err == nil {
		t.Fatal("LoadState() error = nil, want a parse error")
	}
}

// TestTemplateOmitsModelField 验证模板不再生成模型名，只保留子 Agent 模型占位。
func TestTemplateOmitsModelField(t *testing.T) {
	withConfigDir(t)

	template := DefaultTemplate()
	if strings.Contains(template, `"model"`) {
		t.Fatalf("template contains a model field, want none:\n%s", template)
	}
	if !strings.Contains(template, `"subagent_model"`) {
		t.Fatalf("template missing subagent_model:\n%s", template)
	}
}
