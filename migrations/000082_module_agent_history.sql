-- +goose Up
-- Existing entries were authored in user sessions. Keep that history intact.
ALTER TABLE module_revisions ADD COLUMN access_token_id uuid REFERENCES access_tokens(id) ON DELETE SET NULL;
ALTER TABLE module_commits ADD COLUMN access_token_id uuid REFERENCES access_tokens(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE module_commits DROP COLUMN access_token_id;
ALTER TABLE module_revisions DROP COLUMN access_token_id;
