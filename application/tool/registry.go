package tool

import (
	"context"
	"encoding/json"
	"fmt"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
)

// ToolRegistry 保存一次 Agent 会话使用的稳定工具集合。
type ToolRegistry struct {
	// ordered 保持工具注册顺序，供模型定义列表稳定输出。
	ordered []Tool
	// byName 提供按工具名进行的常数时间查找。
	byName map[string]Tool
}

// NewToolRegistry 创建工具注册表并依次注册给定工具。
func NewToolRegistry(toolList ...Tool) (*ToolRegistry, error) {
	registry := &ToolRegistry{
		ordered: make([]Tool, 0, len(toolList)),
		byName:  make(map[string]Tool, len(toolList)),
	}
	for _, tool := range toolList {
		if err := registry.Register(tool); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

// Register 在注册表供 Agent 轮次使用前加入一个工具。
func (r *ToolRegistry) Register(tool Tool) error {
	if r == nil {
		return fmt.Errorf("register tool: registry is nil")
	}
	if tool == nil {
		return fmt.Errorf("register tool: tool is nil")
	}
	name := tool.Definition().Name
	if name == "" {
		return fmt.Errorf("register tool: name is empty")
	}
	if r.byName == nil {
		r.byName = make(map[string]Tool)
	}
	if _, exists := r.byName[name]; exists {
		return fmt.Errorf("register tool %q: duplicate name", name)
	}
	r.ordered = append(r.ordered, tool)
	r.byName[name] = tool
	return nil
}

// Definitions 返回工具定义的副本，避免调用方修改注册表中的 schema。
func (r *ToolRegistry) Definitions() []agenttool.ToolDefinition {
	definitions := make([]agenttool.ToolDefinition, 0, len(r.ordered))
	for _, tool := range r.ordered {
		definition := tool.Definition()
		definition.InputSchema = append(json.RawMessage(nil), definition.InputSchema...)
		definitions = append(definitions, definition)
	}
	return definitions
}

// Refs 返回按注册顺序排列的工具引用。
func (r *ToolRegistry) Refs() []agentsession.ToolRef {
	refs := make([]agentsession.ToolRef, 0, len(r.ordered))
	for _, tool := range r.ordered {
		refs = append(refs, agentsession.ToolRef{
			Name: tool.Definition().Name,
			Kind: agentsession.ToolKindFunction,
		})
	}
	return refs
}

// Lookup 按名称返回已注册的工具。
func (r *ToolRegistry) Lookup(name string) (Tool, bool) {
	if r == nil {
		return nil, false
	}
	tool, ok := r.byName[name]
	return tool, ok
}

// Has 报告指定名称的工具是否已经注册。
func (r *ToolRegistry) Has(name string) bool {
	if r == nil {
		return false
	}
	_, ok := r.byName[name]
	return ok
}

// IsConcurrencySafe 判断一次工具调用能否并发执行；未知工具、空注册表以及发生
// panic 的判断都按独占执行处理。
func (r *ToolRegistry) IsConcurrencySafe(
	name string,
	arguments json.RawMessage,
) (safe bool) {
	if r == nil {
		return false
	}
	tool, ok := r.byName[name]
	if !ok {
		return false
	}
	defer func() {
		if recover() != nil {
			safe = false
		}
	}()
	return tool.IsConcurrencySafe(arguments)
}

// Execute 按名称查找并执行工具；工具不存在时返回错误结果。
func (r *ToolRegistry) Execute(
	ctx context.Context,
	execution ToolExecutionContext,
	name string,
	arguments json.RawMessage,
) agenttool.ToolResult {
	tool, ok := r.byName[name]
	if !ok {
		return agenttool.ToolResult{
			Content: fmt.Sprintf("unknown tool %q", name),
			IsError: true,
		}
	}
	return tool.Execute(ctx, execution, arguments)
}
