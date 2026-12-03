package database

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	sqlitegorm "github.com/glebarez/sqlite"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/storage/sqlite/migration"
	"github.com/jiawei666/egent/storage/sqlite/repository"
	"gorm.io/gorm"
)

// openTestMessageStore 按 Open 相同的连接参数打开数据库，模拟另一个 egent 进程。
func openTestMessageStore(t *testing.T, path string) *repository.MessageStore {
	t.Helper()
	ctx := context.Background()

	db, err := gorm.Open(sqlitegorm.Open(sqliteDSN(path)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sqlite connection: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if err := configureSQLite(ctx, sqlDB); err != nil {
		t.Fatalf("configure sqlite: %v", err)
	}
	if err := migration.Up(ctx, sqlDB); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	return repository.NewMessageStore(db, time.UTC)
}

// TestSQLiteDSNRequestsImmediateTransactions 验证连接参数追加了即时写锁。
func TestSQLiteDSNRequestsImmediateTransactions(t *testing.T) {
	if got, want := sqliteDSN("egent.db"), "egent.db?_txlock=immediate"; got != want {
		t.Fatalf("sqliteDSN() = %q, want %q", got, want)
	}
	if got, want := sqliteDSN("egent.db?_pragma=busy_timeout(5000)"), "egent.db?_pragma=busy_timeout(5000)&_txlock=immediate"; got != want {
		t.Fatalf("sqliteDSN() = %q, want %q", got, want)
	}
}

// TestTransactionsTakeWriteLockAtBegin 验证事务在 BEGIN 时就取写锁：
// 开启事务的同一时刻，另一个连接立刻就会遇到数据库忙。
func TestTransactionsTakeWriteLockAtBegin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "egent.db")
	openTestMessageStore(t, path)

	holder := openTestRawDB(t, sqliteDSN(path), 0)
	blocked := openTestRawDB(t, sqliteDSN(path), 100)

	tx := holder.Begin()
	if tx.Error != nil {
		t.Fatalf("Begin() error = %v", tx.Error)
	}
	defer func() {
		_ = tx.Rollback().Error
	}()

	result := blocked.Exec("INSERT INTO sessions (id, created_at, updated_at) VALUES ('session-busy', '2026-01-01', '2026-01-01')")
	err := result.Error
	if err == nil {
		t.Fatal("insert while another transaction is open = nil, want busy error")
	}
	var coder interface{ Code() int }
	if !errors.As(err, &coder) || coder.Code()&0xff != 5 {
		t.Fatalf("insert error = %v, want SQLITE_BUSY", err)
	}
}

// openTestRawDB 按指定 DSN 打开连接，并设置忙等待超时。
func openTestRawDB(t *testing.T, dsn string, busyTimeout time.Duration) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlitegorm.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sqlite connection: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if busyTimeout > 0 {
		if _, err := sqlDB.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeout.Milliseconds())); err != nil {
			t.Fatalf("set busy timeout: %v", err)
		}
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	return db
}

// TestConcurrentAppendFromSeparateConnections 验证两个连接（相当于两个 egent 进程）
// 同时向同一会话追加消息时不会再因为读写升级返回 SQLITE_BUSY。
func TestConcurrentAppendFromSeparateConnections(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "egent.db")
	stores := []*repository.MessageStore{
		openTestMessageStore(t, path),
		openTestMessageStore(t, path),
	}

	const writers, rounds = 8, 20
	var wg sync.WaitGroup
	for index := 0; index < writers; index++ {
		store := stores[index%len(stores)]
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 0; round < rounds; round++ {
				_, err := store.Append(ctx, []domain.Message{{
					SessionID: "session-concurrent",
					Role:      domain.RoleAssistant,
					Parts:     []domain.ContentPart{domain.TextPart{Text: "hello"}},
				}})
				if err != nil {
					t.Errorf("Append() error = %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	messages, err := stores[0].List(ctx, "session-concurrent")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if want := writers * rounds; len(messages) != want {
		t.Fatalf("List() length = %d, want %d", len(messages), want)
	}
	seen := make(map[int64]bool, len(messages))
	for _, message := range messages {
		if seen[message.Sequence] {
			t.Fatalf("duplicate sequence %d", message.Sequence)
		}
		seen[message.Sequence] = true
	}
}
