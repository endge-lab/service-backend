-- +goose Up
CREATE TABLE release_download_tokens
(
    release_id UUID PRIMARY KEY REFERENCES releases (id) ON DELETE CASCADE,
    token_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE release_download_tokens;
