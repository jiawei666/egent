package config

import (
	"net"
	"os"
)

// DefaultAddr 返回共享内核的监听地址，缺省只监听回环。
func DefaultAddr() string {
	if addr := os.Getenv("EGENT_SERVE_ADDR"); addr != "" {
		return addr
	}
	return "127.0.0.1:8765"
}

// Loopback 报告主机名是否只指向本机。
func Loopback(host string) bool {
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
