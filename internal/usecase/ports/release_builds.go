package ports

import (
	"context"
	"time"

	"github.com/endge-lab/service-backend/internal/domain/entities"
)

// ReleaseBuildRepository keeps the optional build separate from metadata reads.
type ReleaseBuildRepository interface {
	StoreReleaseBuild(context.Context, string, string, []byte, entities.ReleaseBuildMetadata) error
	GetReleaseBuild(context.Context, string, string) ([]byte, error)
	StoreReleaseDownloadToken(ctx context.Context, workspaceID, releaseID string, hash, ciphertext []byte) error
	GetReleaseDownloadToken(ctx context.Context, workspaceID, releaseID string) (ciphertext []byte, expiresAt *time.Time, err error)
	DeleteReleaseDownloadToken(ctx context.Context, workspaceID, releaseID string) error
	GetReleaseBuildByDownloadToken(ctx context.Context, identity string, hash []byte) ([]byte, error)
	LockWorkspaceSnapshot(context.Context, string) error
	GetWorkspace(context.Context, string) (*entities.Workspace, error)
}
