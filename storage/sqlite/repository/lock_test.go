package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// codedError 模拟 SQLite 返回的结果码错误。
type codedError struct {
	// code 是模拟的 SQLite 结果码。
	code int
}

// Error 实现 error 接口。
func (e codedError) Error() string {
	return fmt.Sprintf("database is locked (%d)", e.code)
}

// Code 返回模拟的 SQLite 结果码。
func (e codedError) Code() int {
	return e.code
}

// TestIsBusyErrorMatchesBusyCodes 验证普通错误码、扩展错误码和非结果码错误的判断。
func TestIsBusyErrorMatchesBusyCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "busy", err: codedError{code: 5}, want: true},
		{name: "busy snapshot", err: codedError{code: 517}, want: true},
		{name: "wrapped busy", err: fmt.Errorf("append messages: %w", codedError{code: 5}), want: true},
		{name: "constraint", err: codedError{code: 19}, want: false},
		{name: "plain", err: errors.New("database is locked (5) (SQLITE_BUSY)"), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isBusyError(test.err); got != test.want {
				t.Fatalf("isBusyError() = %v, want %v", got, test.want)
			}
		})
	}
}

// TestWithBusyRetryRetriesBusyErrors 验证数据库忙时按退避重试，成功后返回 nil。
func TestWithBusyRetryRetriesBusyErrors(t *testing.T) {
	calls := 0
	err := withBusyRetry(context.Background(), func() error {
		calls++
		if calls <= len(busyRetryDelays) {
			return fmt.Errorf("append messages: %w", codedError{code: 5})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("withBusyRetry() error = %v", err)
	}
	if want := len(busyRetryDelays) + 1; calls != want {
		t.Fatalf("calls = %d, want %d", calls, want)
	}
}

// TestWithBusyRetryReturnsOtherErrors 验证非数据库忙错误不做重试。
func TestWithBusyRetryReturnsOtherErrors(t *testing.T) {
	wantErr := errors.New("broken")
	calls := 0
	err := withBusyRetry(context.Background(), func() error {
		calls++
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("withBusyRetry() error = %v, want %v", err, wantErr)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

// TestWithBusyRetryGivesUpAfterRetries 验证耗尽重试次数后返回最后一次的忙错误。
func TestWithBusyRetryGivesUpAfterRetries(t *testing.T) {
	calls := 0
	err := withBusyRetry(context.Background(), func() error {
		calls++
		return codedError{code: 517}
	})
	if !isBusyError(err) {
		t.Fatalf("withBusyRetry() error = %v, want busy error", err)
	}
	if want := len(busyRetryDelays) + 1; calls != want {
		t.Fatalf("calls = %d, want %d", calls, want)
	}
}

// TestWithBusyRetryStopsOnContextCancel 验证上下文取消后不再等待重试。
func TestWithBusyRetryStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := 0
	start := time.Now()
	err := withBusyRetry(ctx, func() error {
		calls++
		cancel()
		return codedError{code: 5}
	})
	if !isBusyError(err) {
		t.Fatalf("withBusyRetry() error = %v, want busy error", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if elapsed := time.Since(start); elapsed > busyRetryDelays[0] {
		t.Fatalf("elapsed = %s, want short cancel", elapsed)
	}
}
