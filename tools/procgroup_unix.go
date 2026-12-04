//go:build unix

package tools

import (
	"os/exec"
	"syscall"
)

// configureProcessGroup 让命令在独立进程组中启动。
//
// 取消时只杀直接子进程会留下它派生的进程（例如 `go test` 子树）继续运行，
// 轮次结束后仍在读写工作区，因此 bash 工具按进程组管理命令。
func configureProcessGroup(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessGroup 结束整个进程组；取不到进程时返回 nil。
func killProcessGroup(command *exec.Cmd) error {
	if command.Process == nil {
		return nil
	}
	if err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL); err != nil {
		return command.Process.Kill()
	}
	return nil
}
