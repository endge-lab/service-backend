package bootstrap

import (
	"context"

	configuratorauth "github.com/endge-lab/service-backend/internal/api/http/configurator_auth"
	"github.com/endge-lab/service-backend/internal/api/http/mcp"
	httpmiddleware "github.com/endge-lab/service-backend/internal/api/http/middleware"
	"github.com/endge-lab/service-backend/internal/api/http/v1/access_control"
	"github.com/endge-lab/service-backend/internal/api/http/v1/access_token"
	"github.com/endge-lab/service-backend/internal/api/http/v1/action"
	"github.com/endge-lab/service-backend/internal/api/http/v1/ai_assistant"
	"github.com/endge-lab/service-backend/internal/api/http/v1/ai_catalog"
	"github.com/endge-lab/service-backend/internal/api/http/v1/auth_profile"
	"github.com/endge-lab/service-backend/internal/api/http/v1/backend_connection"
	"github.com/endge-lab/service-backend/internal/api/http/v1/backup"
	"github.com/endge-lab/service-backend/internal/api/http/v1/bridge"
	"github.com/endge-lab/service-backend/internal/api/http/v1/build_profile"
	"github.com/endge-lab/service-backend/internal/api/http/v1/commit"
	"github.com/endge-lab/service-backend/internal/api/http/v1/component"
	"github.com/endge-lab/service-backend/internal/api/http/v1/composition"
	"github.com/endge-lab/service-backend/internal/api/http/v1/computation"
	"github.com/endge-lab/service-backend/internal/api/http/v1/configuration"
	"github.com/endge-lab/service-backend/internal/api/http/v1/converter"
	"github.com/endge-lab/service-backend/internal/api/http/v1/data_view"
	"github.com/endge-lab/service-backend/internal/api/http/v1/document_move"
	"github.com/endge-lab/service-backend/internal/api/http/v1/domain"
	"github.com/endge-lab/service-backend/internal/api/http/v1/facet"
	"github.com/endge-lab/service-backend/internal/api/http/v1/filter"
	"github.com/endge-lab/service-backend/internal/api/http/v1/folder"
	"github.com/endge-lab/service-backend/internal/api/http/v1/i18n_bundle"
	"github.com/endge-lab/service-backend/internal/api/http/v1/integration"
	"github.com/endge-lab/service-backend/internal/api/http/v1/mock"
	"github.com/endge-lab/service-backend/internal/api/http/v1/mock_data"
	"github.com/endge-lab/service-backend/internal/api/http/v1/modules"
	"github.com/endge-lab/service-backend/internal/api/http/v1/navigation"
	"github.com/endge-lab/service-backend/internal/api/http/v1/query"
	"github.com/endge-lab/service-backend/internal/api/http/v1/release"
	"github.com/endge-lab/service-backend/internal/api/http/v1/revision"
	httpsession "github.com/endge-lab/service-backend/internal/api/http/v1/session"
	"github.com/endge-lab/service-backend/internal/api/http/v1/simulation"
	"github.com/endge-lab/service-backend/internal/api/http/v1/store"
	"github.com/endge-lab/service-backend/internal/api/http/v1/stream"
	"github.com/endge-lab/service-backend/internal/api/http/v1/style"
	domain_type "github.com/endge-lab/service-backend/internal/api/http/v1/type"
	"github.com/endge-lab/service-backend/internal/api/http/v1/update"
	"github.com/endge-lab/service-backend/internal/api/http/v1/user_state"
	"github.com/endge-lab/service-backend/internal/api/http/v1/vocab"
	"github.com/endge-lab/service-backend/internal/api/http/v1/workspace"
	"github.com/endge-lab/service-backend/internal/api/http/v1/workspace_module"
	"github.com/endge-lab/service-backend/internal/auth"
	"github.com/endge-lab/service-backend/internal/config"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

func HandlerModules() fx.Option {
	return fx.Options(
		fx.Invoke(httpmiddleware.ConfigureTraceMiddleware),
		fx.Provide(
			newAuthResolver,
			auth.NewOIDCAdapter,
			auth.NewLoginAdapterRegistry,
			auth.NewSessionManager,
			fx.Annotate(httpmiddleware.NewAuthMiddleware, fx.As(new(httpmiddleware.AuthMiddleware))),
			httpmiddleware.NewCurrentUserMiddleware,
			configuratorauth.BindUseCase,
			configuratorauth.NewHandler,
			bridge.BindUseCase,
			build_profile.BindUseCase,
			bridge.NewHandler,
			build_profile.NewHandler,
			user_state.BindUseCase,
			user_state.NewHandler,
			access_control.BindUseCase,
			access_token.BindUseCase,
			ai_catalog.BindUseCase,
			ai_assistant.BindUseCase,
			mock_data.BindUseCase,
			workspace.BindUseCase,
			backend_connection.BindUseCase,
			backup.BindUseCase,
			httpsession.BindUseCase,
			integration.BindUseCase,
			facet.BindUseCase,
			folder.BindUseCase,
			domain_type.BindUseCase,
			query.BindUseCase,
			data_view.BindUseCase,
			composition.BindUseCase,
			store.BindUseCase,
			stream.BindUseCase,
			simulation.BindUseCase,
			update.BindUseCase,
			mock.BindUseCase,
			component.BindUseCase,
			action.BindUseCase,
			filter.BindUseCase,
			converter.BindUseCase,
			computation.BindUseCase,
			vocab.BindUseCase,
			i18n_bundle.BindUseCase,
			auth_profile.BindUseCase,
			navigation.BindUseCase,
			style.BindUseCase,
			configuration.BindUseCase,
			revision.BindUseCase,
			commit.BindUseCase,
			domain.BindUseCase,
			document_move.BindUseCase,
			release.BindUseCase,
			workspace.NewHandler,
			access_control.NewHandler,
			access_token.NewHandler,
			ai_catalog.NewHandler,
			ai_assistant.NewHandler,
			mock_data.NewHandler,
			backend_connection.NewHandler,
			backup.NewHandler,
			httpsession.NewHandler,
			integration.NewHandler,
			modules.BindUseCase,
			modules.NewHandler,
			workspace_module.BindUseCase,
			workspace_module.NewHandler,
			facet.NewHandler,
			folder.NewHandler,
			domain_type.NewHandler,
			query.NewHandler,
			data_view.NewHandler,
			composition.NewHandler,
			store.NewHandler,
			stream.NewHandler,
			simulation.NewHandler,
			update.NewHandler,
			mock.NewHandler,
			component.NewHandler,
			action.NewHandler,
			filter.NewHandler,
			converter.NewHandler,
			computation.NewHandler,
			vocab.NewHandler,
			i18n_bundle.NewHandler,
			auth_profile.NewHandler,
			navigation.NewHandler,
			style.NewHandler,
			configuration.NewHandler,
			revision.NewHandler,
			commit.NewHandler,
			domain.NewHandler,
			document_move.NewHandler,
			release.NewHandler,
			mcp.BindUseCases,
			mcp.BindContracts,
			newMCPHandler,
		),
	)
}

func newAuthResolver(lifecycle fx.Lifecycle, cfg *config.Config) (auth.Resolver, error) {
	ctx, cancel := context.WithCancel(context.Background())
	resolver, err := auth.NewResolver(ctx, cfg)
	if err != nil {
		cancel()
		return nil, err
	}
	lifecycle.Append(fx.Hook{OnStop: func(context.Context) error {
		cancel()
		return nil
	}})
	return resolver, nil
}

// newMCPHandler передаёт MCP только сведения для агента, а не всю конфигурацию.
func newMCPHandler(cfg *config.Config, useCases mcp.UseCases, contracts mcp.Contracts, logger *zap.Logger) *mcp.Handler {
	return mcp.NewHandler(mcp.Config{Service: cfg.App.Name, Version: cfg.App.Version, Env: cfg.App.Env, AgentDocsURL: cfg.AgentDocsURL}, useCases, contracts, logger)
}
