package domain

import (
	"context"
	"encoding/json"
	"testing"
)

// TestToolRegistryTreatsUnknownAndPanickingToolsAsExclusive 验证未知工具和分类 panic
// 都按独占工具处理。
func TestToolRegistryTreatsUnknownAndPanickingToolsAsExclusive(t *testing.T) {
	t.Parallel()

	registry, err := NewToolRegistry(panickingConcurrencyTool{})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	if registry.IsConcurrencySafe("missing", nil) {
		t.Fatal("unknown tool was classified as concurrency-safe")
	}
	if registry.IsConcurrencySafe("panics", nil) {
		t.Fatal("panicking classification was not treated as exclusive")
	}
}

// TestToolRegistryHas 验证工具存在性查询和 nil 注册表处理。
func TestToolRegistryHas(t *testing.T) {
	t.Parallel()

	registry, err := NewToolRegistry(panickingConcurrencyTool{})
	if err != nil {
		t.Fatalf("NewToolRegistry() error = %v", err)
	}
	if !registry.Has("panics") {
		t.Fatal("registered tool was not found")
	}
	if registry.Has("missing") {
		t.Fatal("missing tool was reported as registered")
	}
	var nilRegistry *ToolRegistry
	if nilRegistry.Has("panics") {
		t.Fatal("nil registry reported a registered tool")
	}
}

// panickingConcurrencyTool 是并发分类时故意 panic 的测试工具。
type panickingConcurrencyTool struct{}

// Definition 返回 panic 测试工具的定义。
func (panickingConcurrencyTool) Definition() ToolDefinition {
	return ToolDefinition{
		Name:        "panics",
		Description: "Test panic handling.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}
}

// Execute 返回空结果，本测试不会调用。
func (panickingConcurrencyTool) Execute(
	context.Context,
	ToolExecutionContext,
	json.RawMessage,
) ToolResult {
	return ToolResult{}
}

// IsConcurrencySafe 故意 panic，以验证注册表的恢复逻辑。
func (panickingConcurrencyTool) IsConcurrencySafe(json.RawMessage) bool {
	panic("classification failed")
}
