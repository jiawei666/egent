package domain

import (
	"context"
	"encoding/json"
	"fmt"
)

// ToolExecutionContext 是工具调用可获得的 Runtime 身份信息。
//
// 只需要参数的工具可以忽略该值；子 Agent 启动器等依赖 Runtime 的工具用它把
// 子轮次关联到调用方。
type ToolExecutionContext struct {
	// TurnID 是当前轮次标识。
	TurnID string
	// SessionID 是当前会话标识。
	SessionID string
	// AgentType 是当前 Agent 的类型。
	AgentType AgentType
	// ParentTurnID 是父 Agent 轮次标识。
	ParentTurnID string
	// WorkingDirectory 是当前会话的工具根目录；为空时使用工具注册时的默认目录。
	WorkingDirectory string
	// DirectHuman 表示本轮新增输入里有直接人类消息。
	//
	// goal 续行、子 Agent 和压缩摘要都不算人类输入：它们可以驱动工作，
	// 但不能替人做会话级的决定。
	DirectHuman bool
	// GoalTurn 是当前轮次属于第几轮目标续行；0 表示不是续行轮次。
	GoalTurn int
}

// ToolDefinition 是展示给模型的提供商无关工具描述。
type ToolDefinition struct {
	// Name 是工具调用的稳定名称。
	Name string `json:"name"`
	// Description 是工具用途说明。
	Description string `json:"description"`
	// InputSchema 是工具参数的 JSON Schema。
	InputSchema json.RawMessage `json:"input_schema"`
}

// ToolKind 标识工具所属的运行目录类型。
type ToolKind string

const (
	// ToolKindFunction 表示由 Agent 工具注册表执行的函数工具。
	ToolKindFunction ToolKind = "function"
)

// ToolRef 是会话持久化的工具引用。
//
// 只保存恢复工具集合所需的名称、类型和顺序，不保存工具定义或执行依赖。
type ToolRef struct {
	// Name 是工具名称。
	Name string `json:"name"`
	// Kind 是工具类型。
	Kind ToolKind `json:"kind"`
}

// ToolResult 是工具执行后返回给模型的内容。
type ToolResult struct {
	// Content 是工具输出文本。
	Content string `json:"content"`
	// ContentParts 是追加在文本结果后的图片或文档分段。
	ContentParts []ContentPart `json:"content_parts,omitempty"`
	// IsError 表示工具执行是否失败。
	IsError bool `json:"is_error,omitempty"`
	// FileChanges 是本次工具执行产生的文件改动，仅用于观察和渲染。
	FileChanges []FileChange `json:"file_changes,omitempty"`
}

// FileChangeKind 标识文件改动的种类。
type FileChangeKind string

const (
	// FileChangeAdded 表示新建文件。
	FileChangeAdded FileChangeKind = "added"
	// FileChangeUpdated 表示修改已有文件。
	FileChangeUpdated FileChangeKind = "updated"
	// FileChangeDeleted 表示删除文件。
	FileChangeDeleted FileChangeKind = "deleted"
)

// FileChange 描述一次工具调用对单个文件产生的结构化改动。
type FileChange struct {
	// Path 是面向调用方的文件路径。
	Path string `json:"path"`
	// Kind 是文件改动种类。
	Kind FileChangeKind `json:"kind"`
	// UnifiedDiff 是供观察层展示的统一 diff；无内容变化时为空。
	UnifiedDiff string `json:"unified_diff,omitempty"`
	// AddedLines 是新增行数。
	AddedLines int `json:"added_lines,omitempty"`
	// RemovedLines 是删除行数。
	RemovedLines int `json:"removed_lines,omitempty"`
}

// Tool 由具体工具适配器实现。
type Tool interface {
	// Definition 返回提供给模型的工具描述。
	Definition() ToolDefinition
	// Execute 使用给定参数执行工具；实现必须响应 ctx 的取消和截止时间。
	Execute(ctx context.Context, execution ToolExecutionContext, arguments json.RawMessage) ToolResult
	// IsConcurrencySafe 报告这次具体调用能否与同一模型步骤中的其他工具并发。
	// 该判断必须同步、无副作用且能在执行前安全调用；只有返回 true 才允许并发。
	IsConcurrencySafe(arguments json.RawMessage) bool
}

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
func (r *ToolRegistry) Definitions() []ToolDefinition {
	definitions := make([]ToolDefinition, 0, len(r.ordered))
	for _, tool := range r.ordered {
		definition := tool.Definition()
		definition.InputSchema = append(json.RawMessage(nil), definition.InputSchema...)
		definitions = append(definitions, definition)
	}
	return definitions
}

// Refs 返回按注册顺序排列的工具引用。
func (r *ToolRegistry) Refs() []ToolRef {
	refs := make([]ToolRef, 0, len(r.ordered))
	for _, tool := range r.ordered {
		refs = append(refs, ToolRef{
			Name: tool.Definition().Name,
			Kind: ToolKindFunction,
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
) ToolResult {
	tool, ok := r.byName[name]
	if !ok {
		return ToolResult{
			Content: fmt.Sprintf("unknown tool %q", name),
			IsError: true,
		}
	}
	return tool.Execute(ctx, execution, arguments)
}
