package modules

import (
	"context"
	"encoding/json"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	catalog "github.com/endge-lab/service-backend/internal/usecase/modules"
)

const maxArchiveSize = catalog.MaxArchiveSize

type UseCase interface {
	AuthorizePublish(context.Context) error
	List(context.Context, bool) ([]entities.Module, error)
	Detail(context.Context, string) (entities.ModuleDetail, error)
	Create(context.Context, entities.Module, []byte) (entities.ModuleDetail, error)
	Patch(context.Context, string, int64, *string, *string) (entities.Module, error)
	SetDeleted(context.Context, string, int64, bool) (entities.Module, error)
	Publish(context.Context, string, []byte) (entities.ModuleVersion, error)
	Version(context.Context, string, string, bool) (entities.ModuleVersion, error)
	ReadAsset([]byte, string) ([]byte, error)

	Catalog(context.Context, bool) ([]entities.ModuleCatalogItem, error)
	CatalogItem(context.Context, string) (entities.ModuleCatalogItem, error)
	CreateEmpty(context.Context, entities.Module) (entities.Module, error)
	State(context.Context, string) (entities.ModuleDraftState, error)
	SaveFolder(context.Context, string, entities.ModuleFolder, int, bool) (entities.ModuleFolder, error)
	CreateDocument(context.Context, string, string, json.RawMessage) (entities.ModuleDocument, error)
	PatchDocument(context.Context, string, string, string, json.RawMessage, int) (entities.ModuleDocument, error)
	DocumentHistory(context.Context, string, string, string) ([]entities.ModuleDocumentRevision, error)
	SaveResource(context.Context, string, entities.ModuleResource, int, bool) (entities.ModuleResource, error)
	UploadArtifact(context.Context, string, []byte) (entities.ModuleArtifact, bool, error)
	ReadArtifactAsset(context.Context, string, string, string, string) ([]byte, error)
	PublishCommit(context.Context, string, int64, string, []string) (entities.ModuleCommit, bool, error)
	Commits(context.Context, string, int, int) ([]entities.ModuleCommit, int, error)
	CommitDiff(context.Context, string, string, string) (entities.ModuleCommitDiff, error)
	RestoreCommit(context.Context, string, string, int64) (entities.ModuleCommit, error)
	Usage(context.Context, string, catalog.UsageQuery) (catalog.UsagePage, error)
}

type boundUseCase struct {
	*catalog.UseCase
	*catalog.Content
}

// PublishCommit disambiguates the legacy ZIP Publish from module commit publication.
func (u boundUseCase) PublishCommit(ctx context.Context, identity string, expected int64, message string, delivered []string) (entities.ModuleCommit, bool, error) {
	return u.Content.Publish(ctx, identity, expected, message, delivered)
}

// Publish keeps the legacy SemVer ZIP publication route.
func (u boundUseCase) Publish(ctx context.Context, identity string, data []byte) (entities.ModuleVersion, error) {
	return u.UseCase.Publish(ctx, identity, data)
}

func BindUseCase(useCase *catalog.UseCase, content *catalog.Content) UseCase {
	return boundUseCase{UseCase: useCase, Content: content}
}
