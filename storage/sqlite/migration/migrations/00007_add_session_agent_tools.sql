-- +goose Up
ALTER TABLE sessions ADD COLUMN agent_type TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN tool_refs TEXT NOT NULL DEFAULT '[]';
-- 旧会话没有 Agent 类型；按父子关系回填当前支持的两类会话 Agent。
-- 早期子 Agent 还未记录 parent_session_id，标题中的 sub_ 前缀是当时的稳定标识。
UPDATE sessions
SET agent_type = CASE
  WHEN parent_session_id <> '' OR substr(title, 1, 4) = 'sub_' THEN 'sub'
  ELSE 'main'
END;

-- 历史会话直接写入当时的默认函数工具集合，之后由会话快照保持一致。
UPDATE sessions
SET tool_refs = CASE
  WHEN agent_type = 'sub' THEN '[
    {"name":"read","kind":"function"},
    {"name":"bash","kind":"function"},
    {"name":"edit","kind":"function"},
    {"name":"write","kind":"function"},
    {"name":"grep","kind":"function"},
    {"name":"find","kind":"function"},
    {"name":"ls","kind":"function"}
  ]'
  ELSE '[
    {"name":"read","kind":"function"},
    {"name":"bash","kind":"function"},
    {"name":"edit","kind":"function"},
    {"name":"write","kind":"function"},
    {"name":"grep","kind":"function"},
    {"name":"find","kind":"function"},
    {"name":"ls","kind":"function"},
    {"name":"subagent","kind":"function"}
  ]'
END;

-- +goose Down
ALTER TABLE sessions DROP COLUMN tool_refs;
ALTER TABLE sessions DROP COLUMN agent_type;
