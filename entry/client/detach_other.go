//go:build !unix && !windows

package client

import (
	"syscall"
)

// detached 在非 Unix 平台不设置会话属性，客户端退出后内核仍带缓冲继续服务。
func detached() *syscall.SysProcAttr {
	return nil
}
