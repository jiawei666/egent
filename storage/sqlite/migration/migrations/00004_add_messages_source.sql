-- +goose Up
ALTER TABLE messages
    ADD COLUMN source TEXT NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE messages DROP COLUMN source;
