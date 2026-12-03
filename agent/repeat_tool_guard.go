package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jiawei666/egent/domain"
)

const (
	// repeatGentleThreshold 是首次发出重复调用提醒的连续次数。
	repeatGentleThreshold = 3
	// repeatDetailThreshold 是第二次也就是最后一次发出重复调用提醒的连续次数。
	repeatDetailThreshold = 6
	// repeatArgumentsPreviewChars 是详细提醒中展示的参数预览字符上限。
	repeatArgumentsPreviewChars = 500
	// repeatRestartTool 是成功执行后重置重复链的工具名。
	//
	// send_message 用于等待父或子 Agent 的回复，重复等待是正常行为。
	repeatRestartTool = "send_message"
)

// repeatToolGuard 跟踪同一工具调用的连续重复次数。
//
// 连续指同一工具名加规范化参数不间断出现；中间插入任何其他调用都会把计数重置
// 为 1。与 dsh 的 repeat-tool-reminder 一致，这里只提醒，从不阻断调用。
type repeatToolGuard struct {
	// key 是最近一次被跟踪调用的身份。
	key string
	// count 是该调用连续出现的次数。
	count int
}

// observe 记录一次工具调用，在命中阈值时返回对应的运行时反馈。
func (g *repeatToolGuard) observe(call domain.ToolCallPart, result domain.ToolResult) string {
	name := strings.TrimSpace(call.Name)
	if name == "" {
		return ""
	}
	// 成功等待父或子 Agent 之后，前后两次相同调用不属于同一个循环。
	if name == repeatRestartTool && !result.IsError {
		g.key = ""
		g.count = 0
		return ""
	}

	key := name + "\x00" + canonicalArguments(call.Arguments)
	if g.key == key {
		g.count++
	} else {
		g.key = key
		g.count = 1
	}

	switch g.count {
	case repeatGentleThreshold:
		return repeatGentleNotice(name)
	case repeatDetailThreshold:
		return repeatDetailNotice(name, g.count, call.Arguments)
	default:
		return ""
	}
}

// reset 清空重复链，用于人类插话后重新计数。
func (g *repeatToolGuard) reset() {
	g.key = ""
	g.count = 0
}

// canonicalArguments 把工具参数转换为忽略键顺序的稳定文本。
//
// encoding/json 解码到 map 后会按 key 排序输出，因此同名同值的参数即使书写
// 顺序不同也能得到同一结果；无法解析成 JSON 时退回原始文本。
func canonicalArguments(arguments json.RawMessage) string {
	if len(arguments) == 0 {
		return ""
	}
	var decoded any
	if err := json.Unmarshal(arguments, &decoded); err != nil {
		return string(arguments)
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return string(arguments)
	}
	return string(encoded)
}

// repeatGentleNotice 返回首次命中阈值时的提醒正文。
func repeatGentleNotice(toolName string) string {
	return fmt.Sprintf(
		"Runtime notice: you called %s with identical arguments %d times in a "+
			"row. Inspect the previous result before calling again: if the task "+
			"is not complete, change the approach or the arguments instead of "+
			"repeating the same call.",
		toolName,
		repeatGentleThreshold,
	)
}

// repeatDetailNotice 返回后续阈值命中时的提醒正文，附带重复次数和参数预览。
func repeatDetailNotice(
	toolName string,
	count int,
	arguments json.RawMessage,
) string {
	return fmt.Sprintf(
		"Runtime notice: repeated identical tool call.\n"+
			"- tool: %s\n"+
			"- consecutive_calls: %d\n"+
			"- arguments: %s\n"+
			"These calls are not making progress. Do not call this tool with "+
			"these exact arguments again: inspect the latest result and choose "+
			"a different action, different arguments, or finish the task if "+
			"enough evidence has been gathered.",
		toolName,
		count,
		previewArguments(arguments),
	)
}

// previewArguments 返回截断到上限的参数文本，被截断时标注省略量。
func previewArguments(arguments json.RawMessage) string {
	text := strings.TrimSpace(string(arguments))
	if text == "" {
		return "(none)"
	}
	runes := []rune(text)
	if len(runes) <= repeatArgumentsPreviewChars {
		return text
	}
	return fmt.Sprintf(
		"%s… (%d characters omitted)",
		string(runes[:repeatArgumentsPreviewChars]),
		len(runes)-repeatArgumentsPreviewChars,
	)
}
