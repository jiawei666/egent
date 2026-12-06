-- +goose Up
-- 记录会话最近一次真实模型请求覆盖到的历史位置与实际用量。
-- 上下文估算只对锚之后的新增消息做估算，重启后沿用同一条锚。
ALTER TABLE sessions ADD COLUMN context_anchor_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN context_anchor_sequence INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN context_anchor_envelope TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sessions DROP COLUMN context_anchor_envelope;
ALTER TABLE sessions DROP COLUMN context_anchor_sequence;
ALTER TABLE sessions DROP COLUMN context_anchor_tokens;
