package documents

import (
	"context"
	"testing"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
)

func TestMoveDocumentsChecksAuthProfilePermissionsBeforeTransaction(t *testing.T) {
	input := MoveDocumentsInput{
		FolderIdentity: "shared",
		Placement:      "workspace",
		Documents: []MoveDocumentInput{
			{Collection: entities.CollectionTypes, Identity: "Airport", ExpectedRevision: 1},
			{Collection: entities.CollectionAuthProfiles, Identity: "warehouse", ExpectedRevision: 1},
		},
	}
	for _, tc := range []struct {
		name  string
		token *entities.AccessTokenPrincipal
		code  string
	}{
		{name: "editor session", code: "workspace_admin_required"},
		{name: "admin's write token", token: &entities.AccessTokenPrincipal{Scope: "write"}, code: "access_token_admin_forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := entities.WithCurrentActor(context.Background(), entities.CurrentActor{User: &entities.User{ID: "u-1"}})
			access := entities.WorkspaceAccess{Role: "editor", OwnerRole: "editor"}
			if tc.token != nil {
				access.OwnerRole = "admin"
				ctx = entities.WithAccessToken(ctx, *tc.token)
			}
			ctx = entities.WithWorkspaceAccess(ctx, access)
			// Пакет с административным документом отклоняется до обращения к БД.
			result, err := (&Lifecycle{}).MoveDocuments(ctx, input)
			if domainerrors.CodeOf(err) != tc.code || result.Moved != 0 || len(result.Documents) != 0 {
				t.Fatalf("expected %s and no changes, got %+v, %v", tc.code, result, err)
			}
		})
	}
}
