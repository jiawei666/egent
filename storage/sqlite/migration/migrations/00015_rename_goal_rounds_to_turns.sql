-- +goose Up
-- 统一术语：goal 的续行单位叫 turn，和会话内轮次保持一致。
ALTER TABLE goals RENAME COLUMN rounds_started TO turns_started;
ALTER TABLE goals RENAME COLUMN max_rounds TO max_turns;

-- +goose Down
ALTER TABLE goals RENAME COLUMN turns_started TO rounds_started;
ALTER TABLE goals RENAME COLUMN max_turns TO max_rounds;
