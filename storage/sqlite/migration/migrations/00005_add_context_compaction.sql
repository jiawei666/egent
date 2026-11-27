-- +goose Up
-- Context compaction metadata is stored separately from raw messages.
ALTER TABLE messages ADD COLUMN turn_id TEXT NOT NULL DEFAULT '';
ALTER TABLE messages ADD COLUMN turn_sequence INTEGER NOT NULL DEFAULT 0;
ALTER TABLE messages ADD COLUMN step_seq INTEGER NOT NULL DEFAULT 0;

CREATE INDEX idx_messages_session_turn
    ON messages(session_id, turn_sequence);

CREATE TABLE context_compactions (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    turn_id TEXT NOT NULL DEFAULT '',
    turn_sequence INTEGER NOT NULL DEFAULT 0,
    start_sequence INTEGER NOT NULL DEFAULT 0,
    end_sequence INTEGER NOT NULL DEFAULT 0,
    shadowed_message_ids TEXT NOT NULL DEFAULT '[]',
    summary TEXT NOT NULL,
    summary_message_id TEXT NOT NULL,
    summary_message_parts TEXT NOT NULL,
    summary_message_source TEXT NOT NULL DEFAULT '{}',
    summary_message_created_at DATETIME NOT NULL,
    before_tokens INTEGER NOT NULL DEFAULT 0,
    after_tokens INTEGER NOT NULL DEFAULT 0,
    model TEXT NOT NULL DEFAULT '',
    usage TEXT NOT NULL DEFAULT '{}',
    created_at DATETIME NOT NULL
);

CREATE INDEX idx_context_compactions_session_start
    ON context_compactions(session_id, start_sequence);

CREATE INDEX idx_context_compactions_session_turn
    ON context_compactions(session_id, turn_sequence);

-- +goose Down
DROP INDEX idx_context_compactions_session_turn;
DROP INDEX idx_context_compactions_session_start;
DROP TABLE context_compactions;
DROP INDEX idx_messages_session_turn;
ALTER TABLE messages DROP COLUMN step_seq;
ALTER TABLE messages DROP COLUMN turn_sequence;
ALTER TABLE messages DROP COLUMN turn_id;
