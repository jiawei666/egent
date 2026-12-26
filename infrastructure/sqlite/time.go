package sqlite

import (
	"time"
)

// inLocation 将非零时间转换到指定时区；零值保持不变。
func inLocation(value time.Time, location *time.Location) time.Time {
	if value.IsZero() {
		return value
	}
	return value.In(location)
}
