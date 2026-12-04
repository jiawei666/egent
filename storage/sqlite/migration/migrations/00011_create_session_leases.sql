-- +goose Up
-- 记录正在执行轮次的进程占用，用于跨进程避免多个 egent 同时驱动同一会话。
CREATE TABLE session_leases (
    session_id TEXT PRIMARY KEY,
    owner TEXT NOT NULL,
    pid INTEGER NOT NULL DEFAULT 0,
    turn_id TEXT NOT NULL DEFAULT '',
    acquired_at DATETIME NOT NULL,
    heartbeat_at DATETIME NOT NULL
);

-- +goose Down
DROP TABLE session_leases;
