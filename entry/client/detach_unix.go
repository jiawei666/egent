//go:build unix

package client

import "syscall"

// processExited 用信号 0 检查进程是否已退出，不发送实际信号。
func processExited(pid uint32) bool {
	return syscall.Kill(int(pid), 0) == syscall.ESRCH
}

// detached 让内核进程脱离客户端会话，客户端退出后继续运行。
func detached() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
