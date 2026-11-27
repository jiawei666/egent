package tools

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ignorePattern 描述一条已解析的 .gitignore 规则。
type ignorePattern struct {
	// pattern 是去除前缀符号后的 glob 模式。
	pattern string
	// negated 表示该规则以 ! 开头，用于重新包含路径。
	negated bool
	// dirOnly 表示规则只匹配目录。
	dirOnly bool
	// anchored 表示规则从工作区根目录开始匹配。
	anchored bool
}

// pathFilter 使用工作区根目录的 .gitignore 规则过滤路径。
type pathFilter struct {
	// root 是工作区绝对根目录。
	root string
	// patterns 是按文件顺序解析出的规则。
	patterns []ignorePattern
}

// newPathFilter 读取并解析工作区根目录的 .gitignore；读取失败时返回空规则集。
func newPathFilter(root string) *pathFilter {
	filter := &pathFilter{root: root}
	file, err := os.Open(filepath.Join(root, ".gitignore"))
	if err != nil {
		return filter
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pattern := ignorePattern{}
		if strings.HasPrefix(line, "!") {
			pattern.negated = true
			line = strings.TrimPrefix(line, "!")
		}
		if strings.HasSuffix(line, "/") {
			pattern.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			pattern.anchored = true
			line = strings.TrimPrefix(line, "/")
		}
		if line == "" {
			continue
		}
		pattern.pattern = filepath.ToSlash(line)
		filter.patterns = append(filter.patterns, pattern)
	}
	return filter
}

// ignored 报告路径是否应被忽略；后续否定规则可以覆盖先前匹配。
func (f *pathFilter) ignored(filename string, isDir bool) bool {
	relative, err := filepath.Rel(f.root, filename)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false
	}
	relative = filepath.ToSlash(relative)
	if relative == "." {
		return false
	}
	if relative == ".git" || strings.HasPrefix(relative, ".git/") {
		return true
	}

	ignored := false
	for _, pattern := range f.patterns {
		if pattern.dirOnly && !isDir {
			continue
		}
		if ignorePatternMatches(pattern, relative) {
			ignored = !pattern.negated
		}
	}
	return ignored
}

// ignorePatternMatches 判断单条忽略规则是否匹配相对路径。
func ignorePatternMatches(pattern ignorePattern, relative string) bool {
	if pattern.anchored || strings.Contains(pattern.pattern, "/") {
		return matchGlob(pattern.pattern, relative)
	}

	parts := strings.Split(relative, "/")
	for _, part := range parts {
		ok, err := path.Match(pattern.pattern, part)
		if err == nil && ok {
			return true
		}
	}
	return false
}
