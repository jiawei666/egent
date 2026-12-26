package session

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

// RestorableToolRefs 按快照顺序挑选能从当前目录恢复的工具引用。
//
// 规则来自会话快照语义：只认 function 种类，重名只取第一次，目录里没有的跳过；
// 其余顺序不变。被跳过的引用一并返回，由调用方决定是否告警。
func RestorableToolRefs(
	refs []ToolRef,
	has func(string) bool,
) ([]ToolRef, []ToolRef) {
	restored := make([]ToolRef, 0, len(refs))
	skipped := make([]ToolRef, 0)
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if ref.Kind != "" && ref.Kind != ToolKindFunction {
			skipped = append(skipped, ref)
			continue
		}
		if _, exists := seen[ref.Name]; exists {
			skipped = append(skipped, ref)
			continue
		}
		if has == nil || !has(ref.Name) {
			skipped = append(skipped, ref)
			continue
		}
		seen[ref.Name] = struct{}{}
		restored = append(restored, ref)
	}
	return restored, skipped
}
