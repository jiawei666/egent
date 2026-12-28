//go:build !windows

package bridge

// MkdirTemp 和 WriteFile 已在创建时按 0700 和 0600 限制访问。
func protectUpload(string) error { return nil }
