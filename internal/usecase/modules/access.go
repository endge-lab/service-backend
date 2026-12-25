package modules

import (
	"context"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
)

type agentKey struct{}

// AgentContext marks the MCP transport, without elevating the actor or workspace role.
// The regular REST token policy (including /workspace-modules) stays unchanged.
func AgentContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, agentKey{}, true)
}

// CanReadState uses the current owner grant resolved by CurrentUserMiddleware on
// every request. Never infer platform access from a workspace role.
func CanReadState(ctx context.Context) bool {
	actor, err := shared.Actor(ctx)
	if err != nil {
		return false
	}
	p, ok := entities.AccessTokenFromContext(ctx)
	if !ok {
		return actor.PlatformAdmin
	}
	return ctx.Value(agentKey{}) == true && p.OwnerPlatformAdmin && p.AllWorkspaces &&
		p.WorkspaceID == "" && p.WorkspaceIdentity == "" && p.UserID != "" && p.UserID == actor.User.ID &&
		(p.Scope == entities.AccessTokenScopeRead || p.CanWrite())
}

func requireReader(ctx context.Context) error {
	if !CanReadState(ctx) {
		return domainerrors.Forbidden("module_platform_admin_required", "Module state requires Platform Admin and an all-workspaces token or user session")
	}
	return nil
}

func requirePublisher(ctx context.Context) (string, error) {
	actor, err := shared.Actor(ctx)
	if err != nil {
		return "", err
	}
	if err = requireReader(ctx); err != nil {
		return "", err
	}
	if p, ok := entities.AccessTokenFromContext(ctx); ok && !p.CanWrite() {
		return "", domainerrors.Forbidden("access_token_scope_insufficient", "Module changes require write scope")
	}
	return actor.User.ID, nil
}

// A transfer moves documents out of a workspace and makes a commit.
// History restores can remove entities from the current state.
func requireFlags(ctx context.Context, commit, remove bool) error {
	p, ok := entities.AccessTokenFromContext(ctx)
	if !ok {
		return nil
	}
	if commit && !p.CanCommit {
		return domainerrors.Forbidden("access_token_commit_forbidden", "Access token does not allow commits or releases")
	}
	if remove && !p.CanDelete {
		return domainerrors.Forbidden("access_token_delete_forbidden", "Access token does not allow removal")
	}
	return nil
}

func linkAccess(ctx context.Context, connected bool) (entities.CurrentActor, entities.WorkspaceAccess, error) {
	if _, ok := entities.AccessTokenFromContext(ctx); !ok {
		return shared.AdminContext(ctx)
	}
	actor, scope, err := shared.WriteContext(ctx)
	if err != nil {
		return actor, scope, err
	}
	if _, err = requirePublisher(ctx); err != nil {
		return actor, scope, err
	}
	if !shared.CanAdmin(scope.OwnerRole) {
		return actor, scope, domainerrors.Forbidden("workspace_admin_required", "Workspace Admin role is required")
	}
	return actor, scope, requireFlags(ctx, false, !connected)
}
