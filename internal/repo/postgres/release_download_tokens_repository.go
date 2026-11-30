package postgres

import (
	"context"
	"time"

	"github.com/endge-lab/service-backend/internal/usecase/ports"
)

func (r *EndgeRepository) StoreReleaseDownloadToken(ctx context.Context, workspaceID, releaseID string, hash, ciphertext []byte) error {
	tag, err := r.executor(ctx).Exec(ctx, `
		INSERT INTO release_download_tokens (release_id, token_hash, token_ciphertext, expires_at)
		SELECT id, $3, $4, 'infinity'::timestamptz FROM releases
		WHERE workspace_id = $1 AND id = $2 AND compiled_bundle IS NOT NULL
		ON CONFLICT (release_id) DO UPDATE
		SET token_hash = EXCLUDED.token_hash, token_ciphertext = EXCLUDED.token_ciphertext, expires_at = EXCLUDED.expires_at
	`, workspaceID, releaseID, hash, ciphertext)
	if err == nil && tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return repositoryError(err)
}

func (r *EndgeRepository) GetReleaseDownloadToken(ctx context.Context, workspaceID, releaseID string) ([]byte, *time.Time, error) {
	var ciphertext []byte
	var expiresAt *time.Time
	err := r.executor(ctx).QueryRow(ctx, `
		SELECT token.token_ciphertext, NULLIF(token.expires_at, 'infinity'::timestamptz)
		FROM release_download_tokens AS token JOIN releases AS release ON release.id = token.release_id
		WHERE release.workspace_id = $1 AND release.id = $2 AND token.expires_at > now()
		  AND release.compiled_bundle IS NOT NULL
	`, workspaceID, releaseID).Scan(&ciphertext, &expiresAt)
	return ciphertext, expiresAt, repositoryError(err)
}

func (r *EndgeRepository) DeleteReleaseDownloadToken(ctx context.Context, workspaceID, releaseID string) error {
	_, err := r.executor(ctx).Exec(ctx, `
		DELETE FROM release_download_tokens AS token USING releases AS release
		WHERE token.release_id = release.id AND release.workspace_id = $1 AND release.id = $2
	`, workspaceID, releaseID)
	return repositoryError(err)
}

func (r *EndgeRepository) GetReleaseBuildByDownloadToken(ctx context.Context, identity string, hash []byte) ([]byte, error) {
	var data []byte
	err := r.executor(ctx).QueryRow(ctx, `
		SELECT release.compiled_bundle
		FROM release_download_tokens AS token JOIN releases AS release ON release.id = token.release_id
		JOIN workspaces AS workspace ON workspace.id = release.workspace_id
		WHERE token.token_hash = $1 AND release.identity = $2 AND token.expires_at > now()
		  AND workspace.deleted_at IS NULL AND release.compiled_bundle IS NOT NULL
	`, hash, identity).Scan(&data)
	return data, repositoryError(err)
}
