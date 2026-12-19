package bootstrap

import (
	"github.com/endge-lab/service-backend/internal/config"
	"github.com/endge-lab/service-backend/internal/repo/postgres"
	"github.com/endge-lab/service-backend/internal/repo/postgres/sqlc"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/workspace_state"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"
)

func newEndgeRepository(pool *pgxpool.Pool, cfg *config.Config) *postgres.EndgeRepository {
	return postgres.NewEndgeRepository(pool, cfg.WorkspaceSchemaVersion)
}

type endgeRepositoryPorts struct {
	fx.Out

	BridgeAccess       ports.BridgeAccessRepository
	WorkspaceState     workspace_state.Repository
	Workspaces         ports.WorkspaceRepository
	Integrations       ports.IntegrationRepository
	Modules            ports.ModuleRepository
	ModuleContent      ports.ModuleContentRepository
	BackendConnections ports.BackendConnectionRepository
	AICatalog          ports.AICatalogRepository
	BuildProfiles      ports.BuildProfileRepository
	UserState          ports.UserStateRepository
	AccessControl      ports.AccessControlRepository
	AccessTokens       ports.AccessTokenRepository
	Documents          ports.DocumentRepository
	Facets             ports.FacetRepository
	Revisions          ports.RevisionRepository
	Commits            ports.CommitRepository
	Releases           ports.ReleaseRepository
	ReleaseBuilds      ports.ReleaseBuildRepository
	ReleaseArtifacts   ports.ReleaseArtifactRepository
	Portable           ports.PortableRepository
	Snapshots          ports.SnapshotRepository
}

func exposeEndgeRepository(store *postgres.EndgeRepository) endgeRepositoryPorts {
	return endgeRepositoryPorts{
		BridgeAccess:       store,
		WorkspaceState:     store,
		Workspaces:         store,
		Integrations:       store,
		Modules:            store,
		ModuleContent:      store,
		BackendConnections: store,
		AICatalog:          store,
		BuildProfiles:      store,
		UserState:          store,
		AccessControl:      store,
		AccessTokens:       store,
		Documents:          store,
		Facets:             store,
		Revisions:          store,
		Commits:            store,
		Releases:           store,
		ReleaseBuilds:      store,
		ReleaseArtifacts:   store,
		Portable:           store,
		Snapshots:          store,
	}
}

func RepositoryModules() fx.Option {
	return fx.Options(fx.Provide(
		postgres.NewRepositoryMetrics,
		func(db *pgxpool.Pool) *sqlc.Queries { return sqlc.New(db) },
		fx.Annotate(postgres.NewUserRepository, fx.As(new(ports.UserRepository))),
		newEndgeRepository,
		exposeEndgeRepository,
		postgres.NewFolderRepository,
		postgres.NewTypeRepository,
		postgres.NewQueryRepository,
		postgres.NewDataViewRepository,
		postgres.NewCompositionRepository,
		postgres.NewStoreRepository,
		postgres.NewStreamRepository,
		postgres.NewSimulationRepository,
		postgres.NewUpdateRepository,
		postgres.NewMockRepository,
		postgres.NewComponentRepository,
		postgres.NewActionRepository,
		postgres.NewFilterRepository,
		postgres.NewConverterRepository,
		postgres.NewComputationRepository,
		postgres.NewVocabRepository,
		postgres.NewI18nBundleRepository,
		postgres.NewAuthProfileRepository,
		postgres.NewNavigationRepository,
		postgres.NewStyleRepository,
		postgres.NewConfigurationRepository,
		fx.Annotate(postgres.NewTxManager, fx.As(new(ports.TxManager))),
	))
}
