package tools

import (
	"reflect"
	"testing"
)

// TestBuiltinToolSet 固定内置工具集合，避免已下线的 find 和 ls 被重新注册。
func TestBuiltinToolSet(t *testing.T) {
	t.Parallel()

	registry, err := New()
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	names := make([]string, 0, len(registry.Definitions()))
	for _, definition := range registry.Definitions() {
		names = append(names, definition.Name)
	}
	want := []string{"read", "bash", "edit", "write", "grep"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("Definitions() names = %v, want %v", names, want)
	}

	for _, removed := range []string{"find", "ls"} {
		if _, ok := registry.Lookup(removed); ok {
			t.Errorf("tool %q should not be registered", removed)
		}
	}
}
