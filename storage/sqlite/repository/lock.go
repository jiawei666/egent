package repository

import (
	"context"
	"errors"
	"time"
)

// sqliteBusyCode 是 SQLite 的 SQLITE_BUSY 结果码；扩展结果码的低 8 位同为 5。
const sqliteBusyCode = 5

// busyRetryDelays 是数据库忙时逐次等待的退避时长，长度即最多重试次数。
var busyRetryDelays = []time.Duration{
	50 * time.Millisecond,
	100 * time.Millisecond,
	200 * time.Millisecond,
}

// isBusyError 判断错误是否由 SQLite 报告数据库忙，兼容驱动返回的扩展结果码。
func isBusyError(err error) bool {
	var coder interface{ Code() int }
	if !errors.As(err, &coder) {
		return false
	}
	return coder.Code()&0xff == sqliteBusyCode
}

// withBusyRetry 执行 fn，遇到数据库忙时按退避时长重试，其余错误立即返回。
func withBusyRetry(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; ; attempt++ {
		if err = fn(); !isBusyError(err) {
			return err
		}
		if attempt >= len(busyRetryDelays) {
			return err
		}
		timer := time.NewTimer(busyRetryDelays[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
	}
}
