//go:build !linux && !windows

package mobile

import "os/exec"

func waitTunnel(cmd *exec.Cmd) error { return cmd.Run() }
