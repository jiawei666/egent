package mobile

import (
	"os/exec"
	"runtime"
	"syscall"
)

// systemd 只停止主进程。父线程意外退出时也必须关闭隧道，避免网关端口被复用后继续转发。
func waitTunnel(cmd *exec.Cmd) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return cmd.Run()
}
