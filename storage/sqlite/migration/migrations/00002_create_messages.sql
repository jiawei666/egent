-- +goose Up
CREATE TABLE messages (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    sequence INTEGER NOT NULL,
    role TEXT NOT NULL,
    parts TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    UNIQUE (session_id, sequence),
    CHECK (role IN ('system', 'user', 'assistant', 'tool'))
);

CREATE INDEX idx_messages_session_sequence
    ON messages(session_id, sequence);

-- +goose Down
DROP TABLE messages;
