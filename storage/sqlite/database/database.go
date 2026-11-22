package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/storage/sqlite/migration"
	"github.com/jiawei666/egent/storage/sqlite/repository"
	"gorm.io/gorm"
)

type Database struct {
	db       *gorm.DB
	Sessions *repository.SessionStore
	Messages *repository.MessageStore
	Assets   *repository.AssetStore
}

func Open(ctx context.Context) (*Database, error) {
	path := config.Default.SQLite.Path
	if path == "" {
		return nil, fmt.Errorf("sqlite path is empty: call config.Load first")
	}
	location := config.Default.TimeZone.Location

	db, err := gorm.Open(sqlitegorm.Open(path), &gorm.Config{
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

	return &Database{
		db:       db,
		Sessions: repository.NewSessionStore(db, location),
		Messages: repository.NewMessageStore(db, location),
		Assets:   repository.NewAssetStore(db, location),
	}, nil
}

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

func configureSQLite(ctx context.Context, db *sql.DB) error {
	pragmas := []string{
		"PRAGMA foreign_keys = ON",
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
