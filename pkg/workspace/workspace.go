// Package workspace 定位工作区根目录并展开仓库到当前目录的逐层目录。
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RepositoryRoot 从起始目录向上查找包含 .git 的目录。
//
// 找不到仓库标记时返回空字符串，表示当前目录不在仓库内。
func RepositoryRoot(start string) (string, error) {
	directory := filepath.Clean(start)
	for {
		_, err := os.Stat(filepath.Join(directory, ".git"))
		switch {
		case err == nil:
			return directory, nil
		case errors.Is(err, os.ErrNotExist):
		default:
			return "", fmt.Errorf("workspace: stat repository marker: %w", err)
		}

		parent := filepath.Dir(directory)
		if parent == directory {
			return "", nil
		}
		directory = parent
	}
}

// Directories 返回从根目录到起始目录的逐层目录列表。
//
// 根目录为空或不在起始目录的祖先链上时，只返回起始目录本身。
func Directories(root, start string) ([]string, error) {
	start = filepath.Clean(start)
	if root == "" {
		return []string{start}, nil
	}
	root = filepath.Clean(root)

	relative, err := filepath.Rel(root, start)
	if err != nil {
		return nil, fmt.Errorf("workspace: resolve directory relative to root: %w", err)
	}
	if relative == ".." ||
		strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return []string{start}, nil
	}

	directories := []string{root}
	if relative == "." {
		return directories, nil
	}
	current := root
	for _, part := range strings.Split(relative, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		directories = append(directories, current)
	}
	return directories, nil
}
