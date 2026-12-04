-- +goose Up
-- 会话占用以会话为单位，轮次标识不再存储：进程内串行由 Runtime 内存保证，
-- 表只承担跨进程的会话级占用。
ALTER TABLE session_leases DROP COLUMN turn_id;

-- +goose Down
ALTER TABLE session_leases ADD COLUMN turn_id TEXT NOT NULL DEFAULT '';
