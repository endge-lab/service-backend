-- +goose Up
ALTER TABLE release_download_tokens ADD COLUMN token_ciphertext BYTEA;

-- +goose Down
UPDATE release_download_tokens
SET expires_at = now() + interval '30 days'
WHERE expires_at = 'infinity'::timestamptz;

ALTER TABLE release_download_tokens DROP COLUMN token_ciphertext;
