-- +goose Up
-- 记录接受轮次的进程实例标识。
-- 迁移名沿用 00020，与 00019 拆开只为让新表先稳定；owner 也可以并入建表语句。
-- 进程崩溃后轮次记录会停在 running；新持有者在接管会话占用时据此判断
-- 哪些轮次的原执行进程已经消失，把它们标记为 interrupted。
ALTER TABLE turns ADD COLUMN owner TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE turns DROP COLUMN owner;
