// Package skillmention 解析用户输入中以 /技能名 点名的技能引用。
//
// 点名识别只依赖文本和可用技能名，协议客户端与内核共用这一份规则，不各自实现。
package skillmention

// skillMentionSigil 是用户点名技能的前缀字符，与 TUI 斜杠菜单一致。
const skillMentionSigil = '/'

// Names 按出现顺序返回文本里点名且已知的技能名，重复只保留一次。
//
// known 报告名字是否是当前可用的技能；为 nil 时只受名字格式约束。
// 路径里的斜杠不算点名：/Users/foo、docs/egolite.md 都会被跳过。
func Names(text string, known func(string) bool) []string {
	var names []string
	found := make(map[string]struct{}, 2)
	for index := 0; index < len(text); index++ {
		if text[index] != skillMentionSigil {
			continue
		}
		if index > 0 && isPathJoiner(text[index-1]) {
			continue
		}
		name, next := readMentionName(text, index+1)
		index = next - 1
		if name == "" {
			continue
		}
		if known != nil && !known(name) {
			continue
		}
		if _, exists := found[name]; exists {
			continue
		}
		found[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

// isPathJoiner 报告 sigil 前面的字符是否说明它只是路径分隔符。
func isPathJoiner(char byte) bool {
	switch {
	case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z':
		return true
	case char >= '0' && char <= '9':
		return true
	case char == '-', char == '_', char == '.', char == '/', char == '~':
		return true
	default:
		return false
	}
}

// readMentionName 从 sigil 之后读出技能名，返回名称和扫描结束位置。
func readMentionName(text string, start int) (string, int) {
	end := start
	for end < len(text) {
		char := text[end]
		switch {
		case char >= 'a' && char <= 'z':
		case char >= '0' && char <= '9':
		case char == '-':
		default:
			return text[start:end], end
		}
		end++
	}
	return text[start:end], end
}
