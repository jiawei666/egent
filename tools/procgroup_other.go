//go:build !unix

package tools

import "os/exec"

// configureProcessGroup 在非 unix 平台上没有进程组可设置。
func configureProcessGroup(*exec.Cmd) {}

// killProcessGroup 在非 unix 平台上退化为结束直接子进程。
func killProcessGroup(command *exec.Cmd) error {
	if command.Process == nil {
		return nil
	}
	return command.Process.Kill()
}
