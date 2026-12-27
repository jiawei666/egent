//go:build !unix && !windows

package client

// processExited 在不支持查询进程状态的平台沿用端口探测结果。
func processExited(uint32) bool { return true }
