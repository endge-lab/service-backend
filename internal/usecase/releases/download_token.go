package releases

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
)

const downloadTokenPrefix = "endge_rel_"

type DownloadToken struct {
	Token     string
	ExpiresAt *time.Time // Set only for a legacy credential whose secret cannot be recovered.
}

// IssueDownloadToken rotates the download credential of an immutable compiled release.
func (s *UseCase) IssueDownloadToken(ctx context.Context, identity string) (DownloadToken, error) {
	_, scope, err := shared.AdminContext(ctx)
	if err != nil {
		return DownloadToken{}, err
	}
	release, err := s.releases.GetReleaseMetadata(ctx, scope.Workspace.ID, identity)
	if err != nil {
		return DownloadToken{}, shared.MapNotFound(err)
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return DownloadToken{}, err
	}
	token := downloadTokenPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	ciphertext, err := s.keyring.Encrypt(token, downloadTokenAAD(release.ID))
	if err != nil {
		return DownloadToken{}, err
	}
	if err := s.builds.StoreReleaseDownloadToken(ctx, scope.Workspace.ID, release.ID, hash[:], ciphertext); err != nil {
		return DownloadToken{}, shared.MapNotFound(err)
	}
	return DownloadToken{Token: token}, nil
}

func (s *UseCase) GetDownloadToken(ctx context.Context, identity string) (DownloadToken, error) {
	_, scope, err := shared.AdminContext(ctx)
	if err != nil {
		return DownloadToken{}, err
	}
	release, err := s.releases.GetReleaseMetadata(ctx, scope.Workspace.ID, identity)
	if err != nil {
		return DownloadToken{}, shared.MapNotFound(err)
	}
	ciphertext, expiresAt, err := s.builds.GetReleaseDownloadToken(ctx, scope.Workspace.ID, release.ID)
	if errors.Is(err, ports.ErrNotFound) {
		return DownloadToken{}, nil
	}
	if err != nil {
		return DownloadToken{}, err
	}
	if expiresAt != nil || len(ciphertext) == 0 {
		return DownloadToken{ExpiresAt: expiresAt}, nil
	}
	token, err := s.keyring.Decrypt(ciphertext, downloadTokenAAD(release.ID))
	return DownloadToken{Token: token}, err
}

func downloadTokenAAD(releaseID string) []byte {
	return []byte("release-download-token:" + releaseID)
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
