package modules

import (
	"context"
	"testing"

	"github.com/endge-lab/service-backend/internal/domain/entities"
)

func TestModuleAgentUsesCurrentOwnerAndScope(t *testing.T) {
	actor := entities.CurrentActor{User: &entities.User{ID: "owner"}}
	session := entities.WithCurrentActor(context.Background(), actor)
	p := entities.AccessTokenPrincipal{UserID: "owner", AllWorkspaces: true, OwnerPlatformAdmin: true, Scope: entities.AccessTokenScopeWrite}
	check := func(name string, ctx context.Context, read, write bool) {
		t.Helper()
		_, err := requirePublisher(ctx)
		if CanReadState(ctx) != read || (err == nil) != write {
			t.Fatalf("%s: read=%v publisher error=%v", name, CanReadState(ctx), err)
		}
	}
	check("REST token", entities.WithAccessToken(session, p), false, false)
	agent := func() context.Context { return AgentContext(entities.WithAccessToken(session, p)) }
	check("existing token", agent(), true, true)
	p.OwnerPlatformAdmin = false
	check("role revoked", agent(), false, false)
	p.OwnerPlatformAdmin = true
	p.Scope = entities.AccessTokenScopeRead
	check("read", agent(), true, false)
	p.WorkspaceIdentity = "one"
	check("conflicting workspace", agent(), false, false)
	p.WorkspaceIdentity = ""
	p.UserID = "other"
	check("different owner", agent(), false, false)
	check("ordinary session", session, false, false)
	actor.PlatformAdmin = true
	check("platform session", entities.WithCurrentActor(context.Background(), actor), true, true)
}
