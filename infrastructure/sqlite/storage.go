package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/infrastructure/instancelock"
)

// Open 在打开数据库前独占数据目录，迁移和恢复完成后才允许接收请求。
func Open(ctx context.Context) (*Database, error) {
	path := config.Default.SQLite.Path
	if path == "" {
		return nil, errors.New("kernel: empty database path")
	}
	lock, err := instancelock.Acquire(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("kernel: lock data directory: %w", err)
	}
	db, err := openDatabase(ctx, path)
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	closeConnection := db.close
	db.close = sync.OnceValue(func() error {
		return errors.Join(closeConnection(), lock.Close())
	})
	if _, err := db.Turns.RecoverInterruptedTurns(ctx, time.Now()); err != nil {
		return nil, errors.Join(fmt.Errorf("kernel: recover turns: %w", err), db.Close())
	}
	return db, nil
}
