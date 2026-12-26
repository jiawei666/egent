//go:build unix

package client

import (
	"syscall"
)

// detached 让内核进程脱离客户端会话，客户端退出后继续运行。
func detached() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
