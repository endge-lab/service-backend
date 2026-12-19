package workspace_module

import (
	"context"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	catalog "github.com/endge-lab/service-backend/internal/usecase/modules"
)

// UseCase is the workspace-scoped port of shared modules.
type UseCase interface {
	Links(context.Context) ([]entities.ModuleLink, error)
	SetLink(context.Context, string, bool, int) (*entities.Workspace, bool, error)
	WorkspaceUsage(context.Context, string) ([]entities.ModuleUsageReference, error)
	ReadArtifactAsset(context.Context, string, string, string, string) ([]byte, error)
	Transfer(context.Context, string, catalog.TransferRequest, bool) (catalog.TransferResult, error)
}

// BindUseCase exposes the module content use case as the HTTP port.
func BindUseCase(content *catalog.Content) UseCase { return content }
