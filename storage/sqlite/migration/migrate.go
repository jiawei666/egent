// Package migration 从嵌入文件执行 SQLite schema 迁移。
package migration

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sync"

	"github.com/pressly/goose/v3"
)

// migrationFiles 保存随程序嵌入的 SQL 迁移文件。
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// upMu 串行化迁移执行。
//
// goose 的 base FS 和 dialect 都是包级全局状态，并发执行时后一个调用会覆盖
// 前一个的 FS，导致读取迁移文件失败。
var upMu sync.Mutex

// Up 按版本顺序执行所有尚未应用的迁移。
func Up(ctx context.Context, db *sql.DB) error {
	upMu.Lock()
	defer upMu.Unlock()

	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("open embedded migrations: %w", err)
	}

	goose.SetBaseFS(migrations)
	defer goose.SetBaseFS(nil)

	if err := goose.SetDialect("sqlite3"); err != nil {
		return fmt.Errorf("set migration dialect: %w", err)
	}
	if err := goose.UpContext(ctx, db, "."); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	return nil
}
