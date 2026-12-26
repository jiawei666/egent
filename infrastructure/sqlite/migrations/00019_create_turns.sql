-- +goose Up
-- 每次接受的轮次一行：身份、触发原因、终态与时间。
-- 接受事务把会话内序号、轮次记录、初始输入和目标额度一起提交（ADR 0002）。
CREATE TABLE turns (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    turn_sequence INTEGER NOT NULL,
    parent_turn_id TEXT NOT NULL DEFAULT '',
    agent_type TEXT NOT NULL DEFAULT '',
    trigger TEXT NOT NULL DEFAULT 'input',
    status TEXT NOT NULL DEFAULT 'running',
    goal_turn INTEGER NOT NULL DEFAULT 0,
    failure_reason TEXT NOT NULL DEFAULT '',
    started_at DATETIME NOT NULL,
    finished_at DATETIME,
    UNIQUE (session_id, turn_sequence)
);

CREATE INDEX idx_turns_session_started
    ON turns(session_id, started_at);

CREATE INDEX idx_turns_status_started
    ON turns(status, started_at);

-- +goose Down
DROP INDEX idx_turns_status_started;
DROP INDEX idx_turns_session_started;
DROP TABLE turns;
