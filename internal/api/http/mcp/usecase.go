package mcp

import (
	"context"
	"encoding/json"
	moduleapi "github.com/endge-lab/service-backend/internal/api/http/v1/modules"
	workspacemodule "github.com/endge-lab/service-backend/internal/api/http/v1/workspace_module"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/endge-lab/service-backend/internal/usecase/actions"
	"github.com/endge-lab/service-backend/internal/usecase/auth_profiles"
	"github.com/endge-lab/service-backend/internal/usecase/commits"
	"github.com/endge-lab/service-backend/internal/usecase/components"
	"github.com/endge-lab/service-backend/internal/usecase/compositions"
	"github.com/endge-lab/service-backend/internal/usecase/computations"
	"github.com/endge-lab/service-backend/internal/usecase/configurations"
	"github.com/endge-lab/service-backend/internal/usecase/converters"
	"github.com/endge-lab/service-backend/internal/usecase/data_views"
	"github.com/endge-lab/service-backend/internal/usecase/documents"
	"github.com/endge-lab/service-backend/internal/usecase/facets"
	"github.com/endge-lab/service-backend/internal/usecase/filters"
	"github.com/endge-lab/service-backend/internal/usecase/folders"
	"github.com/endge-lab/service-backend/internal/usecase/i18n_bundles"
	"github.com/endge-lab/service-backend/internal/usecase/mocks"
	"github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/endge-lab/service-backend/internal/usecase/navigations"
	"github.com/endge-lab/service-backend/internal/usecase/portable"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/queries"
	"github.com/endge-lab/service-backend/internal/usecase/revisions"
	"github.com/endge-lab/service-backend/internal/usecase/session"
	"github.com/endge-lab/service-backend/internal/usecase/simulations"
	"github.com/endge-lab/service-backend/internal/usecase/stores"
	"github.com/endge-lab/service-backend/internal/usecase/streams"
	"github.com/endge-lab/service-backend/internal/usecase/styles"
	"github.com/endge-lab/service-backend/internal/usecase/types"
	"github.com/endge-lab/service-backend/internal/usecase/updates"
	"github.com/endge-lab/service-backend/internal/usecase/vocabs"
	"github.com/endge-lab/service-backend/internal/usecase/workspaces"
	"go.uber.org/fx"
)

// DocumentUseCase — CRUD-порт коллекции документов; тот же use case обслуживает REST.
type DocumentUseCase interface {
	List(context.Context, ports.DocumentFilter) ([]entities.Document, error)
	Get(context.Context, string, bool) (*entities.Document, error)
	Create(context.Context, documents.CreateInput) (*entities.Document, error)
	Patch(context.Context, string, documents.PatchInput, int) (*entities.Document, error)
	Delete(context.Context, string, int) (*entities.Document, error)
	Restore(context.Context, string, int) (*entities.Document, error)
}

// SessionUseCase возвращает пользователя и доступные ему workspace.
type SessionUseCase interface {
	Current(context.Context) (*session.Result, error)
}

// WorkspaceUseCase использует те же правила авторизации и жизненного цикла workspace, что REST.
type WorkspaceUseCase interface {
	Authorize(context.Context, string) (entities.WorkspaceAccess, error)
	ListAccess(context.Context) ([]entities.WorkspaceAccess, error)
	ListArchive(context.Context) ([]entities.WorkspaceAccess, error)
	Create(context.Context, workspaces.CreateInput) (*entities.Workspace, error)
	Patch(context.Context, string, workspaces.PatchInput, int) (*entities.Workspace, error)
	Delete(context.Context, string, int) (*entities.Workspace, error)
	Restore(context.Context, string, int) (*entities.Workspace, error)
}

// DomainUseCase читает рабочий snapshot workspace.
type DomainUseCase interface {
	Live(context.Context) (json.RawMessage, error)
}

// RevisionUseCase читает историю ревизий документа и восстанавливает документ к ревизии
// (REST /api/v1/domain/documents/{type}/{identity}/revisions).
type RevisionUseCase interface {
	List(context.Context, string, string, ports.RevisionListOptions) (ports.RevisionPage, error)
	Get(context.Context, string, string, string) (*entities.Revision, error)
	Restore(context.Context, string, string, string, int) (*entities.Document, error)
}

// CommitUseCase строит план с документами, фиксирует ожидающие ревизии и читает историю коммитов.
type CommitUseCase interface {
	PlanWithDocuments(context.Context) (*commits.Plan, error)
	Create(context.Context, string, string, int64) (*entities.Commit, error)
	List(context.Context) ([]entities.Commit, error)
	Get(context.Context, string) (*entities.Commit, error)
}

// MoveUseCase атомарно переносит документы в одну папку (REST /api/v1/domain/documents/move).
type MoveUseCase interface {
	MoveDocuments(context.Context, documents.MoveDocumentsInput) (documents.MoveDocumentsResult, error)
}

// FacetUseCase — фасеты и документы фасетов; тот же use case обслуживает REST /api/v1/facets.
type FacetUseCase interface {
	List(context.Context, bool) ([]entities.Document, error)
	Get(context.Context, string, bool) (*entities.Document, error)
	Create(context.Context, facets.FacetCreateInput) (*entities.Document, error)
	Patch(context.Context, string, facets.FacetPatchInput, int) (*entities.Document, error)
	Delete(context.Context, string, int) (*entities.Document, error)
	Restore(context.Context, string, int) (*entities.Document, error)
	ListRevisions(context.Context, string) ([]entities.Revision, error)
	GetRevision(context.Context, string, string) (*entities.Revision, error)
	RestoreRevision(context.Context, string, string, int) (*entities.Document, error)
	ListDocuments(context.Context, string, ports.DocumentFilter) ([]entities.Document, error)
	GetDocument(context.Context, string, string, bool) (*entities.Document, error)
	CreateDocument(context.Context, string, facets.FacetDocumentCreateInput) (*entities.Document, error)
	PatchDocument(context.Context, string, string, facets.FacetDocumentPatchInput, int) (*entities.Document, error)
	DeleteDocument(context.Context, string, string, int) (*entities.Document, error)
	RestoreDocument(context.Context, string, string, int) (*entities.Document, error)
	ListDocumentRevisions(context.Context, string, string) ([]entities.Revision, error)
	GetDocumentRevision(context.Context, string, string, string) (*entities.Revision, error)
	RestoreDocumentRevision(context.Context, string, string, string, int) (*entities.Document, error)
}

// ModuleUseCase composes the same two application ports used by REST.
type ModuleUseCase interface {
	Documents(context.Context, string, bool) ([]entities.ModuleDocument, error)
	Document(context.Context, string, string, string) (entities.ModuleDocument, error)
	Revision(context.Context, string, string) (entities.ModuleRevision, error)
	moduleapi.UseCase
	workspacemodule.UseCase
}

type moduleServices struct {
	*modules.UseCase
	*modules.Content
}

// UseCases — входные порты MCP-инструментов. Documents индексирован именем коллекции.
type UseCases struct {
	Session    SessionUseCase
	Workspaces WorkspaceUseCase
	Domain     DomainUseCase
	Revisions  RevisionUseCase
	Commits    CommitUseCase
	Facets     FacetUseCase
	Moves      MoveUseCase
	Modules    ModuleUseCase
	Documents  map[string]DocumentUseCase
}

// ConcreteUseCases — application use case, которые MCP вызывает напрямую, без HTTP-петли.
type ConcreteUseCases struct {
	fx.In

	Session        *session.UseCase
	Workspaces     *workspaces.UseCase
	Portable       *portable.UseCase
	Revisions      *revisions.UseCase
	Commits        *commits.UseCase
	Facets         *facets.UseCase
	Lifecycle      *documents.Lifecycle
	Folders        *folders.UseCase
	Types          *types.UseCase
	Queries        *queries.UseCase
	DataViews      *data_views.UseCase
	Compositions   *compositions.UseCase
	Stores         *stores.UseCase
	Streams        *streams.UseCase
	Simulations    *simulations.UseCase
	Updates        *updates.UseCase
	Mocks          *mocks.UseCase
	Components     *components.UseCase
	Actions        *actions.UseCase
	Filters        *filters.UseCase
	Converters     *converters.UseCase
	Computations   *computations.UseCase
	Vocabs         *vocabs.UseCase
	I18nBundles    *i18n_bundles.UseCase
	AuthProfiles   *auth_profiles.UseCase
	Navigations    *navigations.UseCase
	Styles         *styles.UseCase
	Configurations *configurations.UseCase
	ModuleCatalog  *modules.UseCase
	ModuleContent  *modules.Content
}

// BindUseCases предоставляет concrete use case как порты MCP.
func BindUseCases(in ConcreteUseCases) UseCases {
	return UseCases{
		Session:    in.Session,
		Workspaces: in.Workspaces,
		Domain:     in.Portable,
		Revisions:  in.Revisions,
		Commits:    in.Commits,
		Facets:     in.Facets,
		Moves:      in.Lifecycle,
		Modules:    moduleServices{in.ModuleCatalog, in.ModuleContent},
		Documents: map[string]DocumentUseCase{
			entities.CollectionFolders:        in.Folders,
			entities.CollectionTypes:          in.Types,
			entities.CollectionQueries:        in.Queries,
			entities.CollectionDataViews:      in.DataViews,
			entities.CollectionCompositions:   in.Compositions,
			entities.CollectionStores:         in.Stores,
			entities.CollectionStreams:        in.Streams,
			entities.CollectionSimulations:    in.Simulations,
			entities.CollectionUpdates:        in.Updates,
			entities.CollectionMocks:          in.Mocks,
			entities.CollectionComponents:     in.Components,
			entities.CollectionActions:        in.Actions,
			entities.CollectionFilters:        in.Filters,
			entities.CollectionConverters:     in.Converters,
			entities.CollectionComputations:   in.Computations,
			entities.CollectionVocabs:         in.Vocabs,
			entities.CollectionI18nBundles:    in.I18nBundles,
			entities.CollectionAuthProfiles:   in.AuthProfiles,
			entities.CollectionNavigations:    in.Navigations,
			entities.CollectionStyles:         in.Styles,
			entities.CollectionConfigurations: in.Configurations,
		},
	}
}
