package database

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"github.com/jiawei666/egent/config"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// captureSlog 把默认 slog 指向缓冲区，返回该缓冲区。
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buffer := &bytes.Buffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buffer, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
	})
	return buffer
}

// TestSQLLoggerWritesFailedQueryToSlog 验证 SQL 失败日志进 slog（进程日志文件），
// 而不是写标准输出：TUI 占着备用屏幕时，直接写终端会把界面冲成乱码。
func TestSQLLoggerWritesFailedQueryToSlog(t *testing.T) {
	buffer := captureSlog(t)

	path := filepath.Join(t.TempDir(), "egent.db")
	db, err := gorm.Open(sqlitegorm.Open(sqliteDSN(path)), &gorm.Config{
		Logger: slogLogger{},
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sqlite connection: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if err := db.Exec("SELECT * FROM missing_table").Error; err == nil {
		t.Fatal("query against a missing table should fail")
	}

	logged := buffer.String()
	if !strings.Contains(logged, "sql failed") {
		t.Fatalf("slog output = %q, want a failed sql record", logged)
	}
	if !strings.Contains(logged, "missing_table") {
		t.Fatalf("slog output = %q, want the failing statement", logged)
	}
}

// TestSQLLoggerSkipsFastQueries 验证正常查询和「查不到记录」都不写日志，
// 只留下失败和超过阈值的慢查询。
func TestSQLLoggerSkipsFastQueries(t *testing.T) {
	buffer := captureSlog(t)

	if _, ok := (&slogLogger{}).LogMode(gormlogger.Info).(slogLogger); !ok {
		t.Fatal("LogMode should return a usable gorm logger")
	}
	slogLogger{}.Trace(
		context.Background(),
		time.Now(),
		func() (string, int64) { return "SELECT 1", 1 },
		nil,
	)
	slogLogger{}.Trace(
		context.Background(),
		time.Now(),
		func() (string, int64) { return "SELECT 1", 0 },
		gorm.ErrRecordNotFound,
	)

	if logged := buffer.String(); logged != "" {
		t.Fatalf("slog output = %q, want no records for fast queries", logged)
	}
}

// TestSQLLoggerLogsSlowQuery 验证超过阈值的查询按慢 SQL 记一条告警。
func TestSQLLoggerLogsSlowQuery(t *testing.T) {
	buffer := captureSlog(t)

	// 把起始时间回拨，构造一条确定超阈值的查询，不靠睡眠等时间。
	slogLogger{}.Trace(
		context.Background(),
		time.Now().Add(-time.Second),
		func() (string, int64) { return "SELECT * FROM messages", 1032 },
		nil,
	)

	logged := buffer.String()
	if !strings.Contains(logged, "slow sql") {
		t.Fatalf("slog output = %q, want a slow sql record", logged)
	}
	if !strings.Contains(logged, "rows=1032") {
		t.Fatalf("slog output = %q, want the affected row count", logged)
	}
}

// TestOpenRoutesSQLLogToSlog 验证 Open 给 GORM 装的是本包的 slog logger，
// 而不是默认那个写标准输出的实现。
func TestOpenRoutesSQLLogToSlog(t *testing.T) {
	captureSlog(t)

	previous := config.Default
	t.Cleanup(func() {
		config.Default = previous
	})
	config.Default.SQLite.Path = filepath.Join(t.TempDir(), "egent.db")
	config.Default.TimeZone.Location = time.UTC

	opened, err := Open(context.Background())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	sqlDB, err := opened.db.DB()
	if err != nil {
		t.Fatalf("get sqlite connection: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if _, ok := opened.db.Logger.(slogLogger); !ok {
		t.Fatalf("gorm logger = %T, want database.slogLogger", opened.db.Logger)
	}
}
