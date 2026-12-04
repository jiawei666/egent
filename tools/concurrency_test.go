package tools

import (
	"encoding/json"
	"testing"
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
	}
	for _, test := range tests {
		if got := registry.IsConcurrencySafe(test.name, nil); got != test.safe {
			t.Errorf("%s IsConcurrencySafe() = %t, want %t", test.name, got, test.safe)
		}
	}
}

// TestBashConcurrencySafetyFollowsArgument 验证 bash 只有显式声明 parallel 才并发。
func TestBashConcurrencySafetyFollowsArgument(t *testing.T) {
	t.Parallel()

	registry, err := New()
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	tests := []struct {
		// name 是场景名称。
		name string
		// arguments 是传给 bash 的原始参数。
		arguments string
		// safe 是期望的并发安全判断。
		safe bool
	}{
		{name: "missing argument", arguments: `{"command":"ls"}`, safe: false},
		{name: "explicit false", arguments: `{"command":"ls","parallel":false}`, safe: false},
		{name: "explicit true", arguments: `{"command":"ls","parallel":true}`, safe: true},
		{name: "nil arguments", arguments: ``, safe: false},
		{name: "invalid json", arguments: `{"command":`, safe: false},
	}
	for _, test := range tests {
		got := registry.IsConcurrencySafe("bash", json.RawMessage(test.arguments))
		if got != test.safe {
			t.Errorf("%s: IsConcurrencySafe() = %t, want %t", test.name, got, test.safe)
		}
	}
}
