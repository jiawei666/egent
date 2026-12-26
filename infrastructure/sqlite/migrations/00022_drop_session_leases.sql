-- +goose Up
-- 启动时已取得单实例锁，无需再按会话续租。
DROP TABLE session_leases;

-- +goose Down
-- 只恢复表结构，旧进程的占用已失效。
CREATE TABLE session_leases (
    session_id TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    pid INTEGER NOT NULL DEFAULT 0,
    acquired_at DATETIME NOT NULL,
    heartbeat_at DATETIME NOT NULL
);
