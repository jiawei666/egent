package tui

import (
	"os"
	"path/filepath"
	"strings"
)

// completeDirectoryPath 补全目录路径，返回补全结果和是否发生变化。
//
// 只补全目录：唯一命中时补全名字并追加斜杠，方便继续输入下一层；多个命中时
// 补到它们的公共前缀。路径开头的 ~ 保持原样，不替换成家目录展示。
func completeDirectoryPath(value string) (string, bool) {
	if value == "" {
		return value, false
	}
	if value == "~" {
		value = "~" + string(os.PathSeparator)
	}
	directory, prefix := splitDirectoryPrefix(value)
	entries, err := os.ReadDir(expandHome(directory))
	if err != nil {
		return value, false
	}
	matches := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		matches = append(matches, entry.Name())
	}
	if len(matches) == 0 {
		return value, false
	}
	completed := longestCommonPrefix(matches)
	if len(matches) == 1 {
		completed = matches[0]
	}
	if completed == prefix {
		return value, false
	}
	next := value[:len(value)-len(prefix)] + completed
	if len(matches) == 1 {
		next += string(os.PathSeparator)
	}
	return next, true
}

// splitDirectoryPrefix 把路径拆成用于读取的目录部分和待补全的名字前缀。
func splitDirectoryPrefix(value string) (string, string) {
	if strings.HasSuffix(value, string(os.PathSeparator)) {
		return value, ""
	}
	index := strings.LastIndex(value, string(os.PathSeparator))
	if index < 0 {
		return ".", value
	}
	return value[:index+1], value[index+1:]
}

// longestCommonPrefix 返回一组名字的最长公共前缀。
func longestCommonPrefix(values []string) string {
	if len(values) == 0 {
		return ""
	}
	prefix := values[0]
	for _, value := range values[1:] {
		for !strings.HasPrefix(value, prefix) {
			prefix = prefix[:len(prefix)-1]
			if prefix == "" {
				return ""
			}
		}
	}
	return prefix
}

// expandHome 把路径开头的 ~ 展开成用户家目录。
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~/"))
}
