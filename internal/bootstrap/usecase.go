package bootstrap

import (
	"context"

	"github.com/endge-lab/service-backend/internal/config"
	"github.com/endge-lab/service-backend/internal/domain/access"
	platformbridge "github.com/endge-lab/service-backend/internal/platform/bridge"
	platformencryption "github.com/endge-lab/service-backend/internal/platform/encryption"
	"github.com/endge-lab/service-backend/internal/usecase/access_control"
	"github.com/endge-lab/service-backend/internal/usecase/access_tokens"
	"github.com/endge-lab/service-backend/internal/usecase/actions"
	"github.com/endge-lab/service-backend/internal/usecase/ai_assistant"
	"github.com/endge-lab/service-backend/internal/usecase/ai_catalog"
	"github.com/endge-lab/service-backend/internal/usecase/auth_profiles"
	"github.com/endge-lab/service-backend/internal/usecase/backend_connections"
	"github.com/endge-lab/service-backend/internal/usecase/backups"
	"github.com/endge-lab/service-backend/internal/usecase/build_profiles"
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
	"github.com/endge-lab/service-backend/internal/usecase/history"
	"github.com/endge-lab/service-backend/internal/usecase/i18n_bundles"
	"github.com/endge-lab/service-backend/internal/usecase/integrations"
	"github.com/endge-lab/service-backend/internal/usecase/mock_data"
	"github.com/endge-lab/service-backend/internal/usecase/mocks"
	"github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/endge-lab/service-backend/internal/usecase/navigations"
	"github.com/endge-lab/service-backend/internal/usecase/portable"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/queries"
	"github.com/endge-lab/service-backend/internal/usecase/release_artifacts"
	"github.com/endge-lab/service-backend/internal/usecase/releases"
	"github.com/endge-lab/service-backend/internal/usecase/revisions"
	"github.com/endge-lab/service-backend/internal/usecase/service_info"
	"github.com/endge-lab/service-backend/internal/usecase/session"
	"github.com/endge-lab/service-backend/internal/usecase/simulations"
	"github.com/endge-lab/service-backend/internal/usecase/stores"
	"github.com/endge-lab/service-backend/internal/usecase/streams"
	"github.com/endge-lab/service-backend/internal/usecase/styles"
	"github.com/endge-lab/service-backend/internal/usecase/types"
	"github.com/endge-lab/service-backend/internal/usecase/updates"
	"github.com/endge-lab/service-backend/internal/usecase/user_state"
	"github.com/endge-lab/service-backend/internal/usecase/vocabs"
	"github.com/endge-lab/service-backend/internal/usecase/workspace_state"
	"github.com/endge-lab/service-backend/internal/usecase/workspaces"
	"go.uber.org/fx"
)

func UseCaseModules() fx.Option {
	return fx.Options(fx.Provide(
		releaseArtifactCacheConfig,
		platformbridge.NewConnections,
		newBridgeUseCase,
		newWorkspaceStateCoordinator,
		history.NewRecorder,
		documents.NewLifecycle,
		func(cfg *config.Config) *access.Policy { return cfg.Access },
		access_control.NewUseCase,
		newAccessTokensUseCase,
		ai_catalog.NewUseCase,
		ai_assistant.NewUseCase,
		newMockDataUseCase,
		service_info.NewUseCase,
		workspaces.NewUseCase,
		backend_connections.NewUseCase,
		integrations.NewUseCase,
		modules.NewUseCase,
		newModuleContent,
		session.NewUseCase,
		facets.NewUseCase,
		folders.NewUseCase,
		types.NewUseCase,
		queries.NewUseCase,
		data_views.NewUseCase,
		compositions.NewUseCase,
		stores.NewUseCase,
		streams.NewUseCase,
		simulations.NewUseCase,
		updates.NewUseCase,
		mocks.NewUseCase,
		components.NewUseCase,
		actions.NewUseCase,
		filters.NewUseCase,
		converters.NewUseCase,
		computations.NewUseCase,
		vocabs.NewUseCase,
		i18n_bundles.NewUseCase,
		auth_profiles.NewUseCase,
		navigations.NewUseCase,
		styles.NewUseCase,
		configurations.NewUseCase,
		revisions.NewUseCase,
		commits.NewUseCase,
		portable.NewUseCase,
		fx.Annotate(release_artifacts.NewReader, fx.As(new(ports.ReleaseArtifactReader))),
		releases.NewUseCase,
		backups.NewUseCase,
		build_profiles.NewUseCase,
		newUserStateUseCase,
	))
}

func newUserStateUseCase(repo ports.UserStateRepository, facets ports.FacetRepository, tx ports.TxManager, cfg *config.Config) *user_state.UseCase {
	return user_state.NewUseCase(repo, facets, tx, cfg.UserStateEnvironment)
}

func releaseArtifactCacheConfig(cfg *config.Config) config.ReleaseArtifactCacheConfig {
	return cfg.ReleaseArtifactCache
}

func newWorkspaceStateCoordinator(repository workspace_state.Repository, tx ports.TxManager, artifacts ports.ReleaseArtifactReader, keyring *platformencryption.Keyring, cfg *config.Config) *workspace_state.Coordinator {
	return workspace_state.NewCoordinator(repository, tx, artifacts, keyring, cfg.WorkspaceSchemaVersion)
}

func newMockDataUseCase(lc fx.Lifecycle, g ports.MockGeneratorGateway, cfg *config.Config) *mock_data.UseCase {
	c := cfg.MockGenerator
	u := mock_data.NewUseCase(g, mock_data.Config{Sessions: c.Sessions, PerOwner: c.PerOwner, RequestBytes: c.RequestBytes, BufferBytes: c.BufferBytes, ReadyTimeout: c.ReadyTimeout, IdleTimeout: c.IdleTimeout, WriteTimeout: c.WriteTimeout})
	lc.Append(fx.Hook{OnStart: func(context.Context) error { u.Start(); return nil }, OnStop: func(context.Context) error { u.Close(); return nil }})
	return u
}

// newAccessTokensUseCase передаёт use case только предел срока, а не всю конфигурацию.
func newAccessTokensUseCase(tokens ports.AccessTokenRepository, workspaces ports.WorkspaceRepository, cfg *config.Config) *access_tokens.UseCase {
	return access_tokens.NewUseCase(tokens, workspaces, cfg.AccessTokens.EffectiveMaxTTL())
}

// newModuleContent wires shared module content and attaches it to the live domain
// coordinator so /domain and workspace commit restore include module links.
func newModuleContent(catalog ports.ModuleRepository, content ports.ModuleContentRepository, documentsRepository ports.DocumentRepository, recorder *history.Recorder, tx ports.TxManager, coordinator *workspace_state.Coordinator, cfg *config.Config) *modules.Content {
	value := modules.NewContent(catalog, content, documentsRepository, recorder, tx)
	value.SetAssetBase(cfg.HTTPBasePath)
	coordinator.AttachModules(value)
	return value
}
