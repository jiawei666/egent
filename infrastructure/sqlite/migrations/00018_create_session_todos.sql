-- +goose Up
-- 每个会话一份「本轮作战计划」：整表替换，新一轮开始时清空。
--
-- 清单不跨轮继承：轮次结束时它留在界面上给人看这一轮做了什么，下一轮开始
-- 重新写。跨轮的连续性由 goals 的完成标准和轮次承担，不在这张表里。
CREATE TABLE session_todos (
    session_id TEXT PRIMARY KEY,
    todos TEXT NOT NULL DEFAULT '[]',
    updated_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE session_todos;
