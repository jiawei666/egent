package prompts

import "strings"

// subagentInstruction 是追加在主 Agent 系统提示词之后的子代理职责说明。
const subagentInstruction = "You are a subagent started by the main agent. " +
	"Complete only the delegated task, use tools as needed, and finish with a " +
	"concise report of what you did and found."

// BuildSubagentInstruction 在基础系统提示词后追加子代理职责说明。
func BuildSubagentInstruction(base string) string {
	return strings.TrimRight(base, "\n") + "\n\n" + subagentInstruction + "\n"
}
