package postgres

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/jackc/pgx/v5"
)

// ModuleRenameBlocker runs only on an explicit identity change. Lock the owner
// before inspecting links and immutable manifests, and keep it locked through
// the guarded UPDATE. Do not expose data from other workspaces to the caller.
func (r *EndgeRepository) ModuleRenameBlocker(ctx context.Context, module entities.Module, previous string) (string, error) {
	db := r.executor(ctx)
	var id string
	err := db.QueryRow(ctx, `SELECT id::text FROM modules
    WHERE id=$1 AND revision=$2 AND identity=$3 AND deleted_at IS NULL FOR UPDATE`,
		module.ID, module.Revision, previous).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ports.ErrModuleConflict
	}
	if err != nil {
		return "", err
	}

	var reason string
	err = db.QueryRow(ctx, `SELECT CASE
 WHEN EXISTS(SELECT 1 FROM modules WHERE identity=$3) THEN 'occupied'
 WHEN EXISTS(SELECT 1 FROM workspace_modules WHERE module_id=$1) THEN 'connected'
 WHEN EXISTS(SELECT 1 FROM module_versions WHERE module_id=$1)
   OR EXISTS(SELECT 1 FROM module_artifacts WHERE module_id=$1) THEN 'archive'
 WHEN EXISTS(SELECT 1 FROM workspace_commit_modules WHERE module_identity IN ($2,$3))
   OR EXISTS(SELECT 1 FROM module_transfers WHERE module_id=$1) THEN 'history'
 ELSE '' END`, module.ID, previous, module.Identity).Scan(&reason)
	if err != nil || reason != "" {
		return reason, err
	}

	// Neither abandon old references nor capture references to the new name.
	// Include detached, deleted and archived content that can later be restored.
	// Table names come only from the repository's static document registry.
	ids := `(` + regexp.QuoteMeta(previous) + `|` + regexp.QuoteMeta(module.Identity) + `)`
	ref := `["'\x60]` + ids + `:|\mmodule\s*\(\s*\\?["']` + ids + `\\?["']`
	legacy := `"identity"\s*:\s*"` + ids + `"`
	checks := []string{
		`SELECT 1 FROM workspaces WHERE configuration::text ~ $2`,
		`SELECT 1 FROM facet_documents WHERE configuration::text ~ $2`,
		`SELECT 1 FROM workspace_integrations WHERE configuration::text ~ $2`,
		`SELECT 1 FROM workspace_commit_integrations WHERE configuration::text ~ $2`,
		`SELECT 1 FROM module_documents WHERE data::text ~ $1`,
		`SELECT 1 FROM module_resources WHERE definition::text ~ $1`,
		`SELECT 1 FROM module_revisions WHERE snapshot::text ~ $1`,
		`SELECT 1 FROM module_commit_documents WHERE snapshot::text ~ $1`,
		`SELECT 1 FROM module_commit_resources WHERE snapshot::text ~ $1`,
		`SELECT 1 FROM document_revisions WHERE snapshot::text ~ $1`,
	}
	for _, kind := range slices.Sorted(maps.Keys(documentTables)) {
		if kind != entities.CollectionFolders {
			checks = append(checks, `SELECT 1 FROM `+pgx.Identifier{documentTables[kind]}.Sanitize()+` WHERE data::text ~ $1`)
		}
	}
	var found bool
	err = db.QueryRow(ctx, `SELECT EXISTS(`+strings.Join(checks, " UNION ALL ")+`)`, ref, ref+"|"+legacy).Scan(&found)
	if err != nil {
		return "", err
	}
	if found {
		return "references", nil
	}
	return "", nil
}
