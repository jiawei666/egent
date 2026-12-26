//go:build unix && !aix

package instancelock

import (
	"os"

	"golang.org/x/sys/unix"
)

// openLocked 对打开的文件加非阻塞独占锁，同一进程再次打开也会冲突。
func openLocked(path string) (*os.File, error) {
	return openAndLock(path, func(file *os.File) error {
		for {
			err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
			if err == unix.EINTR {
				continue
			}
			if err == unix.EWOULDBLOCK {
				return ErrHeld
			}
			return err
		}
	})
}

// release 关闭持锁的文件描述符，进程异常退出时系统也会执行相同的释放。
func release(file *os.File) error { return file.Close() }
