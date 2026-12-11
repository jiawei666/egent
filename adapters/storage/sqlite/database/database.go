// Package database 负责打开 SQLite、配置 PRAGMA、执行迁移并装配仓储。
package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"github.com/jiawei666/egent/adapters/storage/sqlite/migration"
	"github.com/jiawei666/egent/adapters/storage/sqlite/repository"
	"github.com/jiawei666/egent/config"
	"gorm.io/gorm"
)

// Database 汇总一个已打开的 SQLite 连接及其各领域仓储。
type Database struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// Sessions 是会话仓储。
	Sessions *repository.SessionStore
	// Messages 是消息仓储。
	Messages *repository.MessageStore
	// Compactions 是上下文压缩检查点仓储。
	Compactions *repository.CompactionStore
	// Leases 是跨进程会话占用仓储。
	Leases *repository.SessionLeaseStore
	// Goals 是跨轮次完成目标仓储。
	Goals *repository.GoalStore
	// Todos 是会话清单仓储。
	Todos *repository.TodoStore
}

// Open 读取全局配置，打开 SQLite，执行迁移并返回仓储集合。
func Open(ctx context.Context) (*Database, error) {
	path := config.Default.SQLite.Path
	if path == "" {
		return nil, fmt.Errorf("sqlite path is empty: call config.Load first")
	}
	location := config.Default.TimeZone.Location

	db, err := gorm.Open(sqlitegorm.Open(sqliteDSN(path)), &gorm.Config{
		Logger:         slogLogger{},
		TranslateError: true,
		NowFunc: func() time.Time {
			return time.Now().In(location)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sqlite connection: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	if err := configureSQLite(ctx, sqlDB); err != nil {
		return nil, err
	}

	if err := migration.Up(ctx, sqlDB); err != nil {
		return nil, err
	}

	messages := repository.NewMessageStore(db, location)
	compactions := repository.NewCompactionStore(db, location)
	sessions := repository.NewSessionStore(db, location)
	leases := repository.NewSessionLeaseStore(db, location)
	goals := repository.NewGoalStore(db, location)
	todos := repository.NewTodoStore(db, location)
	return &Database{
		db:          db,
		Sessions:    sessions,
		Messages:    messages,
		Compactions: compactions,
		Leases:      leases,
		Goals:       goals,
		Todos:       todos,
	}, nil
}

// Close 关闭底层 SQLite 连接。
func (d *Database) Close() error {
	sqlDB, err := d.db.DB()
	if err != nil {
		return fmt.Errorf("get sqlite connection: %w", err)
	}
	if err := sqlDB.Close(); err != nil {
		return fmt.Errorf("close sqlite: %w", err)
	}
	return nil
}

// sqliteDSN 在数据库路径上追加连接参数。
// `_txlock=immediate` 让事务在 BEGIN 时立即取得写锁。消息写入需要先读会话
// 最大序号再插入，WAL 模式下延迟取写锁会在其它 egent 进程同时写入时直接返回
// SQLITE_BUSY，此时 busy_timeout 不会等待，只能整条轮次失败。
func sqliteDSN(path string) string {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "_txlock=immediate"
}

// configureSQLite 设置 WAL、忙等待超时和同步级别。
func configureSQLite(ctx context.Context, db *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA busy_timeout = 5000",
		"PRAGMA synchronous = NORMAL",
	}
	for _, statement := range pragmas {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("configure sqlite: %w", err)
		}
	}
	return nil
}
