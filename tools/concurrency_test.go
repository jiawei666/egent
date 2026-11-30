package tools

import (
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestBuiltinToolConcurrencySafety 验证内置工具的并发安全分类符合预期。
func TestBuiltinToolConcurrencySafety(t *testing.T) {
	t.Parallel()

	registry, err := New()
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	tests := []struct {
		// name 是工具名称。
		name string
		// safe 是期望的并发安全分类。
		safe bool
	}{
		{name: "read", safe: true},
		{name: "grep", safe: true},
		{name: "find", safe: true},
		{name: "ls", safe: true},
		{name: "bash", safe: false},
		{name: "edit", safe: false},
		{name: "write", safe: false},
		{name: domain.PlanToolName, safe: false},
	}
	for _, test := range tests {
		if got := registry.IsConcurrencySafe(test.name, nil); got != test.safe {
			t.Errorf("%s IsConcurrencySafe() = %t, want %t", test.name, got, test.safe)
		}
	}
}
