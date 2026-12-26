-- +goose Up
-- 记录轮次成功结束时的最终消息、累计用量与模型标识。
-- 终态脱离事件流读取时需要这些事实：客户端先断开、稍后再查 GetTurn/WaitTurn
-- 也应拿到"可展示的最终消息"与用量，而不是空值。
ALTER TABLE turns ADD COLUMN final_message_id TEXT NOT NULL DEFAULT '';
ALTER TABLE turns ADD COLUMN input_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE turns ADD COLUMN output_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE turns ADD COLUMN total_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE turns ADD COLUMN model TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE turns DROP COLUMN model;
ALTER TABLE turns DROP COLUMN total_tokens;
ALTER TABLE turns DROP COLUMN output_tokens;
ALTER TABLE turns DROP COLUMN input_tokens;
ALTER TABLE turns DROP COLUMN final_message_id;
