package domain

import (
	"context"
	"encoding/json"
	"fmt"
)

// ToolDefinition is the provider-neutral description shown to a model.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// ToolResult is the content returned to a model after a tool call.
type ToolResult struct {
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

// Tool is implemented by concrete tool adapters.
type Tool interface {
	Definition() ToolDefinition
	Execute(ctx context.Context, arguments json.RawMessage) ToolResult
}

// ToolRegistry holds the stable tool set for one agent session.
type ToolRegistry struct {
	ordered []Tool
	byName  map[string]Tool
}

func NewToolRegistry(toolList ...Tool) (*ToolRegistry, error) {
	registry := &ToolRegistry{
		ordered: make([]Tool, 0, len(toolList)),
		byName:  make(map[string]Tool, len(toolList)),
	}
	for _, tool := range toolList {
		if tool == nil {
			return nil, fmt.Errorf("register tool: tool is nil")
		}
		name := tool.Definition().Name
		if name == "" {
			return nil, fmt.Errorf("register tool: name is empty")
		}
		if _, exists := registry.byName[name]; exists {
			return nil, fmt.Errorf("register tool %q: duplicate name", name)
		}
		registry.ordered = append(registry.ordered, tool)
		registry.byName[name] = tool
	}
	return registry, nil
}

// Definitions returns a copy so callers cannot change registered schemas.
func (r *ToolRegistry) Definitions() []ToolDefinition {
	definitions := make([]ToolDefinition, 0, len(r.ordered))
	for _, tool := range r.ordered {
		definition := tool.Definition()
		definition.InputSchema = append(json.RawMessage(nil), definition.InputSchema...)
		definitions = append(definitions, definition)
	}
	return definitions
}

func (r *ToolRegistry) Execute(ctx context.Context, name string, arguments json.RawMessage) ToolResult {
	tool, ok := r.byName[name]
	if !ok {
		return ToolResult{
			Content: fmt.Sprintf("unknown tool %q", name),
			IsError: true,
		}
	}
	return tool.Execute(ctx, arguments)
}
