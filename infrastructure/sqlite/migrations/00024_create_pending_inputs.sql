-- +goose Up
-- 待处理输入：投给下一轮、但下一轮还没接受的输入先落库。
-- 轮次进程崩溃或后续轮次启动失败时输入不会丢；接受事务消费时同事务删除。
CREATE TABLE pending_inputs (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    position INTEGER NOT NULL,
    role TEXT NOT NULL,
    parts TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT '{}',
    created_at DATETIME NOT NULL,
    UNIQUE (session_id, position)
);

CREATE INDEX idx_pending_inputs_session_created
    ON pending_inputs(session_id, created_at);

-- +goose Down
DROP INDEX idx_pending_inputs_session_created;
DROP TABLE pending_inputs;
