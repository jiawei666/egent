package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/jiawei666/egent/config"
)

// Database 汇总一个已打开的 SQLite 连接及其各领域仓储。
type Database struct {
	// close 只执行一次，先关闭连接再释放目录锁。
	close func() error
	// Sessions 是会话仓储。
	Sessions *SessionStore
	// Messages 是消息仓储。
	Messages *MessageStore
	// Compactions 是上下文压缩检查点仓储。
	Compactions *CompactionStore
	// Goals 是跨轮次完成目标仓储。
	Goals *GoalStore
	// Todos 是会话清单仓储。
	Todos *TodoStore
	// Turns 是轮次接受与记录仓储。
	Turns *TurnStore
	// Pending 是投给下一轮的待处理输入仓储。
	Pending *PendingStore
}

// openDatabase 在目录锁保护下打开 SQLite，执行迁移并装配仓储。
func openDatabase(ctx context.Context, path string) (_ *Database, err error) {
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
	defer func() {
		if err != nil {
			_ = sqlDB.Close()
		}
	}()
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	if err := configureSQLite(ctx, sqlDB); err != nil {
		return nil, err
	}

	if err := Up(ctx, sqlDB); err != nil {
		return nil, err
	}

	messages := NewMessageStore(db, location)
	compactions := NewCompactionStore(db, location)
	sessions := NewSessionStore(db, location)
	goals := NewGoalStore(db, location)
	todos := NewTodoStore(db, location)
	turns := NewTurnStore(db, location)
	pending := NewPendingStore(db, location)
	return &Database{
		close:       sqlDB.Close,
		Sessions:    sessions,
		Messages:    messages,
		Compactions: compactions,
		Goals:       goals,
		Todos:       todos,
		Turns:       turns,
		Pending:     pending,
	}, nil
}

// Close 关闭数据库并释放目录独占锁。
func (d *Database) Close() error { return d.close() }

// sqliteDSN 在数据库路径上追加连接参数。
// `_txlock=immediate` 让事务在 BEGIN 时立即取得写锁。消息写入需要先读会话
// 最大序号再插入，WAL 模式下延迟取写锁会在其他连接同时写入时直接返回
// SQLITE_BUSY，此时 busy_timeout 不会等待，只能整条轮次失败。
func sqliteDSN(path string) string {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	// 取消事务时连接池可能丢弃物理连接。连接级设置需随每次连接建立生效。
	return path + separator + "_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
}

// configureSQLite 为数据库文件启用 WAL。
func configureSQLite(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		return fmt.Errorf("configure sqlite: %w", err)
	}
	return nil
}
