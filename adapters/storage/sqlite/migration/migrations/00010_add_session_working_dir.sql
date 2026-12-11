-- +goose Up
-- 记录会话创建时的工作目录，供侧边栏按项目分组；历史会话保持空目录。
ALTER TABLE sessions ADD COLUMN working_dir TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sessions DROP COLUMN working_dir;
