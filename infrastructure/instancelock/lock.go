// Package instancelock 保证同一数据目录同时只由一个内核持有。
package instancelock

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// lockError 让锁冲突可用不可变的错误值识别。
type lockError string

// Error 返回锁冲突的说明。
func (e lockError) Error() string { return string(e) }

// ErrHeld 表示该目录的内核锁已被占用，可用 errors.Is 判断。
const ErrHeld lockError = "kernel lock already held"

// Acquire 尝试独占数据目录，冲突时立即返回。调用方应持有返回值直到内核关闭。
// 关闭时保留锁文件，避免其他进程在同一路径打开不同文件而绕过互斥。
func Acquire(dir string) (io.Closer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "kernel.lock")
	file, err := openLocked(path)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return closer(sync.OnceValue(func() error { return release(file) })), nil
}

// openAndLock 取得锁文件句柄，失败时不留下打开的文件。
func openAndLock(path string, tryLock func(*os.File) error) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// closer 把只执行一次的释放操作适配为 io.Closer。
type closer func() error

// Close 释放内核锁，多次调用返回首次释放的结果。
func (c closer) Close() error { return c() }
