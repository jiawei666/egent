package database

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// slowQueryThreshold 是记录慢查询的耗时阈值。
//
// 与 GORM 默认 logger 的取值一致：低于阈值的正常查询不进日志文件。
const slowQueryThreshold = 200 * time.Millisecond

// slogLogger 把 GORM 的 SQL 日志写入进程 slog。
//
// 不用 GORM 默认 logger 的原因：它在包初始化时就把 os.Stdout 抓在手里，
// app 里的 log.SetOutput 改不动它。TUI 占着备用屏幕时，一条慢查询日志会直接
// 写进终端，把输入卡片冲成乱码。写 slog 则跟着进程日志落到文件里。
type slogLogger struct{}

// LogMode 返回自身：SQL 日志的级别由本实现按阈值决定，不跟随 GORM 的级别。
func (slogLogger) LogMode(gormlogger.LogLevel) gormlogger.Interface {
	return slogLogger{}
}

// Info 转发 GORM 的信息日志。
func (slogLogger) Info(ctx context.Context, message string, data ...any) {
	slog.InfoContext(nonNilContext(ctx), message, data...)
}

// Warn 转发 GORM 的告警日志。
func (slogLogger) Warn(ctx context.Context, message string, data ...any) {
	slog.WarnContext(nonNilContext(ctx), message, data...)
}

// Error 转发 GORM 的错误日志。
func (slogLogger) Error(ctx context.Context, message string, data ...any) {
	slog.ErrorContext(nonNilContext(ctx), message, data...)
}

// Trace 记录失败的 SQL 和超过阈值的慢查询，其余查询直接跳过。
func (slogLogger) Trace(
	ctx context.Context,
	begin time.Time,
	build func() (string, int64),
	err error,
) {
	// 查不到记录是调用方正常处理的分支，不当错误写日志。
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	elapsed := time.Since(begin)
	if err == nil && elapsed < slowQueryThreshold {
		return
	}
	attributes := []any{"elapsed", elapsed}
	if err != nil {
		attributes = append(attributes, "error", err)
	}
	if build != nil {
		sql, rows := build()
		attributes = append(attributes, "sql", sql, "rows", rows)
	}
	if err != nil {
		slog.ErrorContext(nonNilContext(ctx), "sql failed", attributes...)
		return
	}
	slog.WarnContext(nonNilContext(ctx), "slow sql", attributes...)
}

// nonNilContext 兜住 GORM 传空上下文的情况。
func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
