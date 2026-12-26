package instancelock

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// openLocked 非阻塞独占首字节，Windows 允许锁定空文件末尾以外的区域。
func openLocked(path string) (*os.File, error) {
	return openAndLock(path, func(file *os.File) error {
		flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
		err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
		if err == windows.ERROR_LOCK_VIOLATION {
			return ErrHeld
		}
		return err
	})
}

// release 在关闭句柄前显式解锁，保证正常关闭后可以立即重取。
func release(file *os.File) error {
	err := windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &windows.Overlapped{})
	return errors.Join(err, file.Close())
}
