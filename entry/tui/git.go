package tui

import (
	"context"
	"os/exec"
	"strings"
)

// detectGitBranch 返回工作目录当前的 git 分支名，非 git 仓库返回空。
//
// 只读取当前分支，detached HEAD 或工作目录不可用时返回空，不在界面上
// 回退成提交号。
func detectGitBranch(ctx context.Context, directory string) string {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return ""
	}
	command := exec.CommandContext(
		ctx,
		"git",
		"-C",
		directory,
		"rev-parse",
		"--abbrev-ref",
		"HEAD",
	)
	output, err := command.Output()
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(string(output))
	if branch == "" || branch == "HEAD" {
		return ""
	}
	return branch
}
