-- +goose Up
-- 目标和清单拆成两个对象：步骤清单归 session_todos，goals 只保留完成标准与轮次。
ALTER TABLE goals DROP COLUMN steps;

-- +goose Down
ALTER TABLE goals ADD COLUMN steps TEXT NOT NULL DEFAULT '[]';
