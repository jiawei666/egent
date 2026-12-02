-- +goose Up
ALTER TABLE sessions ADD COLUMN closed_at TIMESTAMP;

-- +goose Down
ALTER TABLE sessions DROP COLUMN closed_at;
