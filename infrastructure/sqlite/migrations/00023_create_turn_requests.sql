-- +goose Up
-- 接受请求的去重凭据：与轮次在同一事务落库，响应丢失后用原键重试。
-- 指纹只取客户端决定的部分，同键同参返回原轮次，同键异参拒绝。
CREATE TABLE turn_requests (
    session_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    turn_id TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    PRIMARY KEY (session_id, request_id)
);

CREATE INDEX idx_turn_requests_turn
    ON turn_requests(turn_id);

-- +goose Down
DROP INDEX idx_turn_requests_turn;
DROP TABLE turn_requests;
