package instancelock

import (
	"errors"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// heldMu 保护本进程从检查文件身份到加锁或关闭的整个过程。
var heldMu sync.Mutex

// held 按实际文件身份识别本进程通过不同路径发起的重复请求。
var held = make(map[*os.File]os.FileInfo)

// openLocked 在 AIX 用进程级记录锁。关闭同一文件的任意描述符都会解锁，
// 因此必须在打开文件前排除本进程已持有的锁。
func openLocked(path string) (*os.File, error) {
	heldMu.Lock()
	defer heldMu.Unlock()
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, existing := range held {
		if os.SameFile(info, existing) {
			return nil, ErrHeld
		}
	}
	return openAndLock(path, func(file *os.File) error {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		err = unix.FcntlFlock(file.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK})
		if err == unix.EACCES || err == unix.EAGAIN {
			return ErrHeld
		}
		if err == nil {
			held[file] = info
		}
		return err
	})
}

// release 关闭文件并解除本进程对它的占用。
func release(file *os.File) error {
	heldMu.Lock()
	defer heldMu.Unlock()
	delete(held, file)
	return file.Close()
}
