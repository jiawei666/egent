package tools

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type ignorePattern struct {
	pattern  string
	negated  bool
	dirOnly  bool
	anchored bool
}

type pathFilter struct {
	root     string
	patterns []ignorePattern
}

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
