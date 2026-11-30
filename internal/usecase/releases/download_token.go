package releases

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"

	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
)

const downloadTokenPrefix = "endge_rel_"
const downloadTokenLifetime = 30 * 24 * time.Hour

// IssueDownloadToken rotates the download credential of an immutable compiled release.
func (s *UseCase) IssueDownloadToken(ctx context.Context, identity string) (string, time.Time, error) {
	_, scope, err := shared.AdminContext(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	release, err := s.releases.GetReleaseMetadata(ctx, scope.Workspace.ID, identity)
	if err != nil {
		return "", time.Time{}, shared.MapNotFound(err)
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", time.Time{}, err
	}
	token := downloadTokenPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	expiresAt := time.Now().UTC().Add(downloadTokenLifetime)
	if err := s.builds.StoreReleaseDownloadToken(ctx, scope.Workspace.ID, release.ID, hash[:], expiresAt); err != nil {
		return "", time.Time{}, shared.MapNotFound(err)
	}
	return token, expiresAt, nil
}

// RevokeDownloadToken invalidates the current link, if any.
func (s *UseCase) RevokeDownloadToken(ctx context.Context, identity string) error {
	_, scope, err := shared.AdminContext(ctx)
	if err != nil {
		return err
	}
	release, err := s.releases.GetReleaseMetadata(ctx, scope.Workspace.ID, identity)
	if err != nil {
		return shared.MapNotFound(err)
	}
	return s.builds.DeleteReleaseDownloadToken(ctx, scope.Workspace.ID, release.ID)
}

// GetBuildByDownloadToken authorizes access only to the compiled artifact bound to the token.
func (s *UseCase) GetBuildByDownloadToken(ctx context.Context, identity, token string) ([]byte, error) {
	if !strings.HasPrefix(token, downloadTokenPrefix) || len(token) != len(downloadTokenPrefix)+base64.RawURLEncoding.EncodedLen(32) {
		return nil, domainerrors.NotFound("not_found", "Bundle download link is unavailable")
	}
	hash := sha256.Sum256([]byte(token))
	data, err := s.builds.GetReleaseBuildByDownloadToken(ctx, identity, hash[:])
	return data, shared.MapNotFound(err)
}
