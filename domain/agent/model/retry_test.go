package model

import (
	"testing"
	"time"
)

func Test重试受增量和尝试次数限制(t *testing.T) {
	for _, tc := range []struct {
		attempt            int
		emitted, transient bool
		delay              time.Duration
	}{
		{1, false, true, 100 * time.Millisecond}, {2, false, true, 200 * time.Millisecond}, {3, false, true, 0}, {1, true, true, 0}, {1, false, false, 0},
	} {
		delay, retry := RetryDelay(tc.attempt, tc.emitted, tc.transient)
		if retry != (tc.delay != 0) || delay != tc.delay {
			t.Errorf("%+v 得到 %v %v", tc, delay, retry)
		}
	}
}
