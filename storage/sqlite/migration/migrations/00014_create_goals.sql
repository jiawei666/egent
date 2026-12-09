-- +goose Up
-- 每个会话最多一个持久 goal：跨轮次续行时反复注入模型上下文的完成目标。
-- revision 用于乐观并发，rounds_started 由续行逻辑原子递增。
CREATE TABLE goals (
    session_id TEXT PRIMARY KEY,
    objective TEXT NOT NULL,
    status TEXT NOT NULL,
    rounds_started INTEGER NOT NULL DEFAULT 0,
    max_rounds INTEGER NOT NULL,
    blocked_reason TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE goals;
