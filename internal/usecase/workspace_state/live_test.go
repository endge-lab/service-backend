package workspace_state

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
)

type liveReadRepository struct {
	Repository
	t           *testing.T
	transaction context.Context
	exports     int
	view        entities.SnapshotView
}

func (r *liveReadRepository) LiveWorkspaceVersion(ctx context.Context, workspaceID string) (string, error) {
	if ctx != r.transaction || workspaceID != "workspace" {
		r.t.Fatal("version must be read in the workspace snapshot transaction")
	}
	return "version", nil
}

func (r *liveReadRepository) ExportLiveWorkspace(ctx context.Context, workspaceID string, view entities.SnapshotView) (json.RawMessage, error) {
	if ctx != r.transaction || workspaceID != "workspace" {
		r.t.Fatal("export must use the same workspace snapshot transaction")
	}
	r.exports++
	r.view = view
	return json.RawMessage(`{"kind":"workspace-snapshot"}`), nil
}

type liveReadTransaction struct {
	ports.TxManager
	ctx context.Context
}

func (tx liveReadTransaction) WithinReadTransaction(_ context.Context, read func(context.Context) error) error {
	return read(tx.ctx)
}

func TestReadLiveSkipsExportForMatchingVersion(t *testing.T) {
	ctx := entities.WithWorkspaceAccess(t.Context(), entities.WorkspaceAccess{Workspace: entities.Workspace{ID: "workspace"}})
	tx, cancel := context.WithCancel(ctx)
	defer cancel()
	repository := &liveReadRepository{t: t, transaction: tx}
	coordinator := &Coordinator{repository: repository, tx: liveReadTransaction{ctx: tx}}

	version, raw, err := coordinator.ReadLive(ctx, entities.SnapshotViewApplication, func(version string) bool { return version == "version" })
	if err != nil || version != "version" || raw != nil || repository.exports != 0 {
		t.Fatalf("matched read: version=%q, raw=%s, exports=%d, err=%v", version, raw, repository.exports, err)
	}

	version, raw, err = coordinator.ReadLive(ctx, entities.SnapshotViewApplication, func(string) bool { return false })
	if err != nil || version != "version" || len(raw) == 0 || repository.exports != 1 || repository.view != entities.SnapshotViewApplication {
		t.Fatalf("changed read: version=%q, raw=%s, exports=%d, err=%v", version, raw, repository.exports, err)
	}
}
