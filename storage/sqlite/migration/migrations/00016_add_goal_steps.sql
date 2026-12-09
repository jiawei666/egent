-- +goose Up
-- 目标下的步骤清单，JSON 数组；简单目标是一层，需要分组时父项带 children。
-- 不单独建表：它和 goal 同生命周期，一个会话只有一份。
ALTER TABLE goals ADD COLUMN steps TEXT NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE goals DROP COLUMN steps;
