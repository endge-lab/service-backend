package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/jackc/pgx/v5"
)

// Module-owned content lives in dedicated tables. Every statement filters by
// module_id so a folder, document or resource can never be attached to another owner.

const moduleFolderSelect = `SELECT f.id::text,f.identity,f.display_name,f.description,p.identity,f.meta,f.revision,f.deleted_at,` + "%s" + `,f.updated_at
	FROM module_folders f LEFT JOIN module_folders p ON p.id=f.parent_id AND p.module_id=f.module_id
	JOIN service_users uu ON uu.id=f.updated_by`

func scanModuleFolder(row scanner) (entities.ModuleFolder, error) {
	var value entities.ModuleFolder
	var updated []byte
	err := row.Scan(&value.ID, &value.Identity, &value.DisplayName, &value.Description, &value.ParentIdentity, &value.Meta, &value.Revision, &value.DeletedAt, &updated, &value.UpdatedAt)
	if err != nil {
		return value, repositoryError(err)
	}
	_ = json.Unmarshal(updated, &value.UpdatedBy)
	return value, nil
}

// LockModule serializes draft mutations and publication of one module.
func (r *EndgeRepository) LockModule(ctx context.Context, moduleID, identity string) (int64, *string, error) {
	var sequence int64
	var published *string
	err := r.executor(ctx).QueryRow(ctx, `SELECT change_sequence,head_commit_id::text FROM modules WHERE id=$1 AND identity=$2 AND deleted_at IS NULL FOR UPDATE`, moduleID, identity).Scan(&sequence, &published)
	return sequence, published, repositoryError(err)
}

// BumpModuleSequence advances the draft sequence when the expected value still matches.
func (r *EndgeRepository) BumpModuleSequence(ctx context.Context, moduleID string, expected *int64) (int64, error) {
	var sequence int64
	query := `UPDATE modules SET change_sequence=change_sequence+1 WHERE id=$1 RETURNING change_sequence`
	args := []any{moduleID}
	if expected != nil {
		query = `UPDATE modules SET change_sequence=change_sequence+1 WHERE id=$1 AND change_sequence=$2 RETURNING change_sequence`
		args = append(args, *expected)
	}
	err := r.executor(ctx).QueryRow(ctx, query, args...).Scan(&sequence)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ports.ErrModuleConflict
	}
	return sequence, err
}

func (r *EndgeRepository) ListModuleFolders(ctx context.Context, moduleID string, includeDeleted bool) ([]entities.ModuleFolder, error) {
	query := fmt.Sprintf(moduleFolderSelect, actorScan("uu")) + ` WHERE f.module_id=$1`
	if !includeDeleted {
		query += ` AND f.deleted_at IS NULL`
	}
	rows, err := r.executor(ctx).Query(ctx, query+` ORDER BY f.identity`, moduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []entities.ModuleFolder{}
	for rows.Next() {
		value, scanErr := scanModuleFolder(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (r *EndgeRepository) GetModuleFolder(ctx context.Context, moduleID, identity string) (entities.ModuleFolder, error) {
	return scanModuleFolder(r.executor(ctx).QueryRow(ctx, fmt.Sprintf(moduleFolderSelect, actorScan("uu"))+` WHERE f.module_id=$1 AND f.identity=$2`, moduleID, identity))
}

// ResolveModuleFolder returns the id of an active folder of the same module.
func (r *EndgeRepository) ResolveModuleFolder(ctx context.Context, moduleID string, identity *string) (*string, error) {
	if identity == nil || strings.TrimSpace(*identity) == "" {
		return nil, nil
	}
	var id string
	err := r.executor(ctx).QueryRow(ctx, `SELECT id::text FROM module_folders WHERE module_id=$1 AND identity=$2 AND deleted_at IS NULL`, moduleID, strings.TrimSpace(*identity)).Scan(&id)
	if err != nil {
		return nil, repositoryError(err)
	}
	return &id, nil
}

func (r *EndgeRepository) ModuleFolderWouldCycle(ctx context.Context, moduleID, folderID, parentID string) (bool, error) {
	var cycle bool
	err := r.executor(ctx).QueryRow(ctx, `WITH RECURSIVE ancestors AS (
		SELECT id,parent_id FROM module_folders WHERE module_id=$1 AND id=$2
		UNION ALL
		SELECT f.id,f.parent_id FROM module_folders f JOIN ancestors a ON f.id=a.parent_id WHERE f.module_id=$1
	) SELECT EXISTS(SELECT 1 FROM ancestors WHERE id=$3)`, moduleID, parentID, folderID).Scan(&cycle)
	return cycle, err
}

func (r *EndgeRepository) UpsertModuleFolder(ctx context.Context, moduleID string, value entities.ModuleFolder, parentID *string, expected int) (entities.ModuleFolder, error) {
	meta := value.Meta
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	var err error
	if expected == 0 {
		_, err = r.executor(ctx).Exec(ctx, `INSERT INTO module_folders(id,module_id,identity,display_name,description,parent_id,meta,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8)`, value.ID, moduleID, value.Identity, value.DisplayName, value.Description, parentID, meta, value.UpdatedBy.ID)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = r.executor(ctx).Exec(ctx, `UPDATE module_folders SET identity=$1,display_name=$2,description=$3,parent_id=$4,meta=$5,deleted_at=$6,updated_by=$7,updated_at=NOW(),revision=revision+1 WHERE module_id=$8 AND id=$9 AND revision=$10`, value.Identity, value.DisplayName, value.Description, parentID, meta, value.DeletedAt, value.UpdatedBy.ID, moduleID, value.ID, expected)
		if err == nil && tag.RowsAffected() != 1 {
			return value, ports.ErrModuleConflict
		}
	}
	if err != nil {
		return value, moduleWriteError(err)
	}
	return r.GetModuleFolder(ctx, moduleID, value.Identity)
}

// MoveModuleFolderChildren reattaches direct children of a deleted folder to its parent.
func (r *EndgeRepository) MoveModuleFolderChildren(ctx context.Context, moduleID, folderID string, parentID *string, actor string) error {
	if _, err := r.executor(ctx).Exec(ctx, `UPDATE module_folders SET parent_id=$1,updated_by=$2,updated_at=NOW(),revision=revision+1 WHERE module_id=$3 AND parent_id=$4 AND deleted_at IS NULL`, parentID, actor, moduleID, folderID); err != nil {
		return err
	}
	if _, err := r.executor(ctx).Exec(ctx, `UPDATE module_documents SET folder_id=$1,updated_by=$2,updated_at=NOW(),revision=revision+1 WHERE module_id=$3 AND folder_id=$4`, parentID, actor, moduleID, folderID); err != nil {
		return err
	}
	_, err := r.executor(ctx).Exec(ctx, `UPDATE module_resources SET folder_id=$1,updated_by=$2,updated_at=NOW(),revision=revision+1 WHERE module_id=$3 AND folder_id=$4`, parentID, actor, moduleID, folderID)
	return err
}

const moduleDocumentSelect = `SELECT d.id::text,d.type,d.identity,d.display_name,d.description,f.identity,d.meta,d.data,d.exported,d.active,d.deleted_at,d.revision,%s,%s,d.created_at,d.updated_at
	FROM module_documents d LEFT JOIN module_folders f ON f.id=d.folder_id AND f.module_id=d.module_id
	JOIN service_users cu ON cu.id=d.created_by JOIN service_users uu ON uu.id=d.updated_by`

func scanModuleDocument(row scanner) (entities.ModuleDocument, error) {
	var value entities.ModuleDocument
	var created, updated []byte
	err := row.Scan(&value.ID, &value.Type, &value.Identity, &value.DisplayName, &value.Description, &value.FolderIdentity, &value.Meta, &value.Data, &value.Exported, &value.Active, &value.DeletedAt, &value.Revision, &created, &updated, &value.CreatedAt, &value.UpdatedAt)
	if err != nil {
		return value, repositoryError(err)
	}
	value.ManagedBy = "user"
	_ = json.Unmarshal(created, &value.CreatedBy)
	_ = json.Unmarshal(updated, &value.UpdatedBy)
	return value, nil
}

func (r *EndgeRepository) ListModuleDocuments(ctx context.Context, moduleID string, includeDeleted bool) ([]entities.ModuleDocument, error) {
	query := fmt.Sprintf(moduleDocumentSelect, actorScan("cu"), actorScan("uu")) + ` WHERE d.module_id=$1`
	if !includeDeleted {
		query += ` AND d.deleted_at IS NULL`
	}
	rows, err := r.executor(ctx).Query(ctx, query+` ORDER BY d.type,d.identity`, moduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []entities.ModuleDocument{}
	for rows.Next() {
		value, scanErr := scanModuleDocument(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (r *EndgeRepository) GetModuleDocument(ctx context.Context, moduleID, kind, identity string) (entities.ModuleDocument, error) {
	return scanModuleDocument(r.executor(ctx).QueryRow(ctx, fmt.Sprintf(moduleDocumentSelect, actorScan("cu"), actorScan("uu"))+` WHERE d.module_id=$1 AND d.type=$2 AND d.identity=$3`, moduleID, kind, identity))
}

func (r *EndgeRepository) InsertModuleDocument(ctx context.Context, moduleID string, value entities.ModuleDocument, folderID *string) (entities.ModuleDocument, error) {
	_, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_documents(id,module_id,type,identity,display_name,description,folder_id,data,meta,exported,active,deleted_at,revision,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		value.ID, moduleID, value.Type, value.Identity, value.DisplayName, value.Description, folderID, value.Data, metaOrEmpty(value.Meta), value.Exported, value.Active, value.DeletedAt, value.Revision, value.CreatedBy.ID, value.UpdatedBy.ID)
	if err != nil {
		return value, moduleWriteError(err)
	}
	return r.GetModuleDocument(ctx, moduleID, value.Type, value.Identity)
}

func (r *EndgeRepository) UpdateModuleDocument(ctx context.Context, moduleID string, value entities.ModuleDocument, expected int, folderID *string) (entities.ModuleDocument, error) {
	tag, err := r.executor(ctx).Exec(ctx, `UPDATE module_documents SET identity=$1,display_name=$2,description=$3,folder_id=$4,data=$5,meta=$6,exported=$7,active=$8,deleted_at=$9,updated_by=$10,updated_at=NOW(),revision=revision+1 WHERE module_id=$11 AND id=$12 AND revision=$13`,
		value.Identity, value.DisplayName, value.Description, folderID, value.Data, metaOrEmpty(value.Meta), value.Exported, value.Active, value.DeletedAt, value.UpdatedBy.ID, moduleID, value.ID, expected)
	if err != nil {
		return value, moduleWriteError(err)
	}
	if tag.RowsAffected() != 1 {
		return value, ports.ErrModuleConflict
	}
	return r.GetModuleDocument(ctx, moduleID, value.Type, value.Identity)
}

// HardDeleteModuleDraftContent clears the draft before a restore writes a commit snapshot.
func (r *EndgeRepository) ReplaceModuleState(ctx context.Context, moduleID, actor string, snapshot entities.ModuleCommitSnapshot) error {
	// Soft-delete everything absent from the snapshot; upsert present rows keeping ids.
	if _, err := r.executor(ctx).Exec(ctx, `UPDATE module_documents SET deleted_at=COALESCE(deleted_at,NOW()),active=FALSE,updated_by=$2,updated_at=NOW(),revision=revision+1 WHERE module_id=$1 AND deleted_at IS NULL`, moduleID, actor); err != nil {
		return err
	}
	if _, err := r.executor(ctx).Exec(ctx, `UPDATE module_resources SET deleted_at=COALESCE(deleted_at,NOW()),updated_by=$2,updated_at=NOW(),revision=revision+1 WHERE module_id=$1 AND deleted_at IS NULL`, moduleID, actor); err != nil {
		return err
	}
	if _, err := r.executor(ctx).Exec(ctx, `SET CONSTRAINTS ALL DEFERRED`); err != nil {
		return err
	}
	if _, err := r.executor(ctx).Exec(ctx, `UPDATE module_folders SET deleted_at=COALESCE(deleted_at,NOW()),updated_by=$2,updated_at=NOW(),revision=revision+1 WHERE module_id=$1 AND deleted_at IS NULL`, moduleID, actor); err != nil {
		return err
	}
	for _, folder := range snapshot.Folders {
		if _, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_folders(id,module_id,identity,display_name,description,meta,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$7)
			ON CONFLICT (module_id,identity) DO UPDATE SET display_name=EXCLUDED.display_name,description=EXCLUDED.description,meta=EXCLUDED.meta,deleted_at=NULL,parent_id=NULL,updated_by=EXCLUDED.updated_by,updated_at=NOW(),revision=module_folders.revision+1`,
			folder.ID, moduleID, folder.Identity, folder.DisplayName, folder.Description, metaOrEmpty(folder.Meta), actor); err != nil {
			return moduleWriteError(err)
		}
	}
	for _, folder := range snapshot.Folders {
		if folder.ParentIdentity == nil {
			continue
		}
		if _, err := r.executor(ctx).Exec(ctx, `UPDATE module_folders f SET parent_id=p.id FROM module_folders p WHERE f.module_id=$1 AND p.module_id=$1 AND f.identity=$2 AND p.identity=$3`, moduleID, folder.Identity, *folder.ParentIdentity); err != nil {
			return err
		}
	}
	for _, document := range snapshot.Documents {
		folderID, err := r.ResolveModuleFolder(ctx, moduleID, document.FolderIdentity)
		if err != nil {
			return err
		}
		if _, err = r.executor(ctx).Exec(ctx, `INSERT INTO module_documents(id,module_id,type,identity,display_name,description,folder_id,data,meta,exported,active,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,TRUE,$11,$11)
			ON CONFLICT (module_id,type,identity) DO UPDATE SET display_name=EXCLUDED.display_name,description=EXCLUDED.description,folder_id=EXCLUDED.folder_id,data=EXCLUDED.data,meta=EXCLUDED.meta,exported=EXCLUDED.exported,active=TRUE,deleted_at=NULL,updated_by=EXCLUDED.updated_by,updated_at=NOW(),revision=module_documents.revision+1`,
			document.ID, moduleID, document.Type, document.Identity, document.DisplayName, document.Description, folderID, document.Data, metaOrEmpty(document.Meta), document.Exported, actor); err != nil {
			return moduleWriteError(err)
		}
	}
	for _, resource := range snapshot.Resources {
		if err := r.upsertModuleResource(ctx, moduleID, resource, actor, true); err != nil {
			return err
		}
	}
	return nil
}

const moduleResourceSelect = `SELECT r.export_id,r.kind,r.contract,r.label,r.description,f.identity,r.artifact_id::text,r.entrypoint,r.definition,r.revision,r.deleted_at,%s,r.updated_at
	FROM module_resources r LEFT JOIN module_folders f ON f.id=r.folder_id AND f.module_id=r.module_id
	JOIN service_users uu ON uu.id=r.updated_by`

func scanModuleResource(row scanner) (entities.ModuleResource, error) {
	var value entities.ModuleResource
	var updated []byte
	var definition []byte
	err := row.Scan(&value.ID, &value.Kind, &value.Contract, &value.Label, &value.Description, &value.FolderIdentity, &value.ArtifactID, &value.Entrypoint, &definition, &value.Revision, &value.DeletedAt, &updated, &value.UpdatedAt)
	if err != nil {
		return value, repositoryError(err)
	}
	if len(definition) > 0 {
		value.Definition = definition
	}
	_ = json.Unmarshal(updated, &value.UpdatedBy)
	return value, nil
}

func (r *EndgeRepository) ListModuleResources(ctx context.Context, moduleID string, includeDeleted bool) ([]entities.ModuleResource, error) {
	query := fmt.Sprintf(moduleResourceSelect, actorScan("uu")) + ` WHERE r.module_id=$1`
	if !includeDeleted {
		query += ` AND r.deleted_at IS NULL`
	}
	rows, err := r.executor(ctx).Query(ctx, query+` ORDER BY r.export_id`, moduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []entities.ModuleResource{}
	for rows.Next() {
		value, scanErr := scanModuleResource(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (r *EndgeRepository) GetModuleResource(ctx context.Context, moduleID, exportID string) (entities.ModuleResource, error) {
	return scanModuleResource(r.executor(ctx).QueryRow(ctx, fmt.Sprintf(moduleResourceSelect, actorScan("uu"))+` WHERE r.module_id=$1 AND r.export_id=$2`, moduleID, exportID))
}

// SaveModuleResource creates (expected=0) or updates a resource with a revision guard.
func (r *EndgeRepository) SaveModuleResource(ctx context.Context, moduleID string, value entities.ModuleResource, expected int, actor string) (entities.ModuleResource, error) {
	folderID, err := r.ResolveModuleFolder(ctx, moduleID, value.FolderIdentity)
	if err != nil {
		return value, err
	}
	if expected == 0 {
		_, err = r.executor(ctx).Exec(ctx, `INSERT INTO module_resources(module_id,export_id,kind,contract,label,description,folder_id,artifact_id,entrypoint,definition,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			moduleID, value.ID, value.Kind, value.Contract, value.Label, value.Description, folderID, value.ArtifactID, value.Entrypoint, nullableJSON(value.Definition), actor)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = r.executor(ctx).Exec(ctx, `UPDATE module_resources SET kind=$1,contract=$2,label=$3,description=$4,folder_id=$5,artifact_id=$6,entrypoint=$7,definition=$8,deleted_at=$9,updated_by=$10,updated_at=NOW(),revision=revision+1 WHERE module_id=$11 AND export_id=$12 AND revision=$13`,
			value.Kind, value.Contract, value.Label, value.Description, folderID, value.ArtifactID, value.Entrypoint, nullableJSON(value.Definition), value.DeletedAt, actor, moduleID, value.ID, expected)
		if err == nil && tag.RowsAffected() != 1 {
			return value, ports.ErrModuleConflict
		}
	}
	if err != nil {
		return value, moduleWriteError(err)
	}
	return r.GetModuleResource(ctx, moduleID, value.ID)
}

func (r *EndgeRepository) upsertModuleResource(ctx context.Context, moduleID string, value entities.ModuleResource, actor string, undelete bool) error {
	folderID, err := r.ResolveModuleFolder(ctx, moduleID, value.FolderIdentity)
	if err != nil {
		return err
	}
	_, err = r.executor(ctx).Exec(ctx, `INSERT INTO module_resources(module_id,export_id,kind,contract,label,description,folder_id,artifact_id,entrypoint,definition,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (module_id,export_id) DO UPDATE SET kind=EXCLUDED.kind,contract=EXCLUDED.contract,label=EXCLUDED.label,description=EXCLUDED.description,folder_id=EXCLUDED.folder_id,artifact_id=EXCLUDED.artifact_id,entrypoint=EXCLUDED.entrypoint,definition=EXCLUDED.definition,deleted_at=NULL,updated_by=EXCLUDED.updated_by,updated_at=NOW(),revision=module_resources.revision+1`,
		moduleID, value.ID, value.Kind, value.Contract, value.Label, value.Description, folderID, value.ArtifactID, value.Entrypoint, nullableJSON(value.Definition), actor)
	return moduleWriteError(err)
}

// InsertModuleRevision appends one immutable entry to the module history.
func (r *EndgeRepository) InsertModuleRevision(ctx context.Context, moduleID string, value entities.ModuleRevision) error {
	_, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_revisions(module_id,change_sequence,entity_kind,entity_type,entity_id,entity_identity,display_name,revision_number,operation,origin_workspace_id,snapshot,checksum,created_by,access_token_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		moduleID, value.ChangeSequence, value.Kind, value.Type, value.EntityID, value.Identity, value.DisplayName, value.Revision, value.Operation, value.OriginWorkspace, value.Snapshot, checksumOf(value.Snapshot), value.CreatedBy.ID, mutationTokenID(ctx))
	return err
}

// CopyWorkspaceDocumentHistory carries existing workspace revisions over to the module on transfer.
func (r *EndgeRepository) CopyWorkspaceDocumentHistory(ctx context.Context, moduleID, workspaceID, kind, documentID string, sequence int64) error {
	_, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_revisions(module_id,change_sequence,entity_kind,entity_type,entity_id,entity_identity,display_name,revision_number,operation,origin_workspace_id,snapshot,checksum,created_by,created_at,access_token_id)
		SELECT $1,$5,'document',document_type,document_id::text,document_identity,COALESCE(snapshot->>'displayName',document_identity),revision_number,'history',workspace_id,snapshot,checksum,created_by,created_at,(SELECT access_token_id FROM mutation_batches WHERE id=document_revisions.mutation_batch_id)
		FROM document_revisions WHERE workspace_id=$2 AND document_type=$3 AND document_id=$4 ORDER BY revision_number`, moduleID, workspaceID, kind, documentID, sequence)
	return err
}

const moduleRevisionSelect = `SELECT x.id::text,x.change_sequence,x.entity_kind,x.entity_type,x.entity_id,x.entity_identity,x.display_name,x.revision_number,x.operation,w.identity,
	x.change_sequence <= COALESCE(hc.change_sequence,0),x.created_at,` + "%s" + `,%s,x.access_token_id::text,pat.name
	FROM module_revisions x LEFT JOIN access_tokens pat ON pat.id=x.access_token_id JOIN service_users u ON u.id=x.created_by LEFT JOIN workspaces w ON w.id=x.origin_workspace_id
	JOIN modules m ON m.id=x.module_id LEFT JOIN module_commits hc ON hc.id=m.head_commit_id`

func scanModuleRevision(row scanner) (entities.ModuleRevision, error) {
	var value entities.ModuleRevision
	var actor, snapshot []byte
	err := row.Scan(&value.ID, &value.ChangeSequence, &value.Kind, &value.Type, &value.EntityID, &value.Identity, &value.DisplayName, &value.Revision, &value.Operation, &value.OriginWorkspace, &value.Committed, &value.CreatedAt, &actor, &snapshot, &value.AccessTokenID, &value.AccessTokenName)
	if err != nil {
		return value, repositoryError(err)
	}
	_ = json.Unmarshal(actor, &value.CreatedBy)
	if len(snapshot) > 0 {
		value.Snapshot = snapshot
	}
	return value, nil
}

// ListModuleRevisions returns the module history newest first with the total count.
func (r *EndgeRepository) ListModuleRevisions(ctx context.Context, moduleID string, filter entities.ModuleRevisionFilter) ([]entities.ModuleRevision, int, error) {
	where := ` WHERE x.module_id=$1 AND ($2='' OR x.entity_kind=$2) AND ($3='' OR x.entity_type=$3) AND ($4='' OR x.entity_id=$4) AND x.change_sequence>$5 AND ($6<=0 OR x.change_sequence<=$6)`
	args := []any{moduleID, filter.Kind, filter.Type, filter.EntityID, filter.AfterSequence, filter.UpToSequence}
	var total int
	if err := r.executor(ctx).QueryRow(ctx, `SELECT COUNT(*) FROM module_revisions x`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.executor(ctx).Query(ctx, fmt.Sprintf(moduleRevisionSelect, actorScan("u"), "NULL::jsonb")+where+` ORDER BY x.change_sequence DESC,x.created_at DESC,x.revision_number DESC LIMIT $7 OFFSET $8`, append(args, limit, filter.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	result := []entities.ModuleRevision{}
	for rows.Next() {
		value, scanErr := scanModuleRevision(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		result = append(result, value)
	}
	return result, total, rows.Err()
}

// GetModuleRevision returns one history entry with its snapshot.
func (r *EndgeRepository) GetModuleRevision(ctx context.Context, moduleID, id string) (entities.ModuleRevision, error) {
	return scanModuleRevision(r.executor(ctx).QueryRow(ctx, fmt.Sprintf(moduleRevisionSelect, actorScan("u"), "x.snapshot")+` WHERE x.module_id=$1 AND x.id::text=$2`, moduleID, id))
}

func checksumOf(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Artifacts.

func (r *EndgeRepository) SaveModuleArtifact(ctx context.Context, moduleID string, value entities.ModuleArtifact) (entities.ModuleArtifact, bool, error) {
	var id string
	err := r.executor(ctx).QueryRow(ctx, `INSERT INTO module_artifacts(module_id,manifest,has_css,archive,sha256,size,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (module_id,sha256) DO NOTHING RETURNING id::text`, moduleID, mustJSON(value.Manifest), value.HasCSS, value.Archive, value.SHA256, value.Size, value.CreatedBy.ID).Scan(&id)
	created := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return value, false, err
	}
	saved, err := r.GetModuleArtifactBySHA(ctx, moduleID, value.SHA256)
	return saved, created, err
}

const moduleArtifactSelect = `SELECT a.id::text,a.sha256,a.has_css,a.size,a.manifest,%s,a.created_at%s FROM module_artifacts a JOIN service_users u ON u.id=a.created_by`

func scanModuleArtifact(row scanner, archive bool) (entities.ModuleArtifact, error) {
	var value entities.ModuleArtifact
	var manifest, actor []byte
	columns := []any{&value.ID, &value.SHA256, &value.HasCSS, &value.Size, &manifest, &actor, &value.CreatedAt}
	if archive {
		columns = append(columns, &value.Archive)
	}
	if err := row.Scan(columns...); err != nil {
		return value, repositoryError(err)
	}
	_ = json.Unmarshal(manifest, &value.Manifest)
	_ = json.Unmarshal(actor, &value.CreatedBy)
	return value, nil
}

func (r *EndgeRepository) GetModuleArtifactBySHA(ctx context.Context, moduleID, sha string) (entities.ModuleArtifact, error) {
	return scanModuleArtifact(r.executor(ctx).QueryRow(ctx, fmt.Sprintf(moduleArtifactSelect, actorScan("u"), "")+` WHERE a.module_id=$1 AND a.sha256=$2`, moduleID, sha), false)
}

func (r *EndgeRepository) GetModuleArtifact(ctx context.Context, moduleID, id string, archive bool) (entities.ModuleArtifact, error) {
	extra := ""
	if archive {
		extra = ",a.archive"
	}
	return scanModuleArtifact(r.executor(ctx).QueryRow(ctx, fmt.Sprintf(moduleArtifactSelect, actorScan("u"), extra)+` WHERE a.module_id=$1 AND a.id::text=$2`, moduleID, id), archive)
}

func (r *EndgeRepository) ListModuleArtifacts(ctx context.Context, moduleID string) ([]entities.ModuleArtifact, error) {
	rows, err := r.executor(ctx).Query(ctx, fmt.Sprintf(moduleArtifactSelect, actorScan("u"), "")+` WHERE a.module_id=$1 ORDER BY a.created_at DESC`, moduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []entities.ModuleArtifact{}
	for rows.Next() {
		value, scanErr := scanModuleArtifact(rows, false)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

// ModuleArtifactInUse reports whether a current resource or any commit of the module references the artifact.
func (r *EndgeRepository) ModuleArtifactInUse(ctx context.Context, moduleID, artifactID string) (bool, error) {
	var found bool
	err := r.executor(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_resources WHERE module_id=$1 AND deleted_at IS NULL AND artifact_id::text=$2)
		OR EXISTS(SELECT 1 FROM module_commit_resources cr JOIN module_commits c ON c.id=cr.commit_id WHERE c.module_id=$1 AND cr.artifact_id::text=$2)`, moduleID, artifactID).Scan(&found)
	return found, err
}

// Commits.

func (r *EndgeRepository) InsertModuleCommit(ctx context.Context, moduleID string, value entities.ModuleCommit, snapshot entities.ModuleCommitSnapshot) (entities.ModuleCommit, error) {
	var sequence int64
	if err := r.executor(ctx).QueryRow(ctx, `SELECT COALESCE(MAX(sequence),0)+1 FROM module_commits WHERE module_id=$1`, moduleID).Scan(&sequence); err != nil {
		return value, err
	}
	value.Sequence = sequence
	if _, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_commits(id,module_id,parent_commit_id,sequence,change_sequence,message,operation,restored_from_id,content_hash,created_by,access_token_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		value.ID, moduleID, value.ParentCommitID, sequence, value.ChangeSequence, value.Message, value.Operation, value.RestoredFromID, value.ContentHash, value.CreatedBy.ID, mutationTokenID(ctx)); err != nil {
		return value, err
	}
	for _, folder := range snapshot.Folders {
		if _, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_commit_folders(commit_id,folder_id,identity,snapshot) VALUES($1,$2,$3,$4)`, value.ID, folder.ID, folder.Identity, mustJSON(folder)); err != nil {
			return value, err
		}
	}
	for _, document := range snapshot.Documents {
		delivered := document.Delivered != nil && *document.Delivered
		raw := mustJSON(document)
		sum := sha256.Sum256(raw)
		if _, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_commit_documents(commit_id,document_id,document_type,identity,exported,delivered,snapshot,checksum) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, value.ID, document.ID, document.Type, document.Identity, document.Exported, delivered, raw, hex.EncodeToString(sum[:])); err != nil {
			return value, err
		}
	}
	for _, resource := range snapshot.Resources {
		if _, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_commit_resources(commit_id,export_id,artifact_id,snapshot) VALUES($1,$2,$3,$4)`, value.ID, resource.ID, resource.ArtifactID, mustJSON(resource)); err != nil {
			return value, err
		}
	}
	if _, err := r.executor(ctx).Exec(ctx, `UPDATE modules SET head_commit_id=$2 WHERE id=$1`, moduleID, value.ID); err != nil {
		return value, err
	}
	return r.GetModuleCommit(ctx, moduleID, value.ID, false)
}

const moduleCommitSelect = `SELECT c.id::text,c.parent_commit_id::text,c.sequence,c.change_sequence,c.message,c.operation,c.restored_from_id::text,c.content_hash,%s,c.created_at,(m.head_commit_id=c.id),c.access_token_id::text,pat.name
	FROM module_commits c LEFT JOIN access_tokens pat ON pat.id=c.access_token_id JOIN modules m ON m.id=c.module_id JOIN service_users u ON u.id=c.created_by`

func scanModuleCommit(row scanner) (entities.ModuleCommit, error) {
	var value entities.ModuleCommit
	var actor []byte
	var current *bool
	if err := row.Scan(&value.ID, &value.ParentCommitID, &value.Sequence, &value.ChangeSequence, &value.Message, &value.Operation, &value.RestoredFromID, &value.ContentHash, &actor, &value.CreatedAt, &current, &value.AccessTokenID, &value.AccessTokenName); err != nil {
		return value, repositoryError(err)
	}
	value.Current = current != nil && *current
	_ = json.Unmarshal(actor, &value.CreatedBy)
	return value, nil
}

func (r *EndgeRepository) GetModuleCommit(ctx context.Context, moduleID, id string, withSnapshot bool) (entities.ModuleCommit, error) {
	value, err := scanModuleCommit(r.executor(ctx).QueryRow(ctx, fmt.Sprintf(moduleCommitSelect, actorScan("u"))+` WHERE c.module_id=$1 AND c.id::text=$2`, moduleID, id))
	if err != nil || !withSnapshot {
		return value, err
	}
	snapshot, err := r.ModuleCommitSnapshot(ctx, value.ID)
	value.Snapshot = &snapshot
	return value, err
}

func (r *EndgeRepository) ListModuleCommits(ctx context.Context, moduleID string, limit, offset int) ([]entities.ModuleCommit, int, error) {
	var total int
	if err := r.executor(ctx).QueryRow(ctx, `SELECT count(*) FROM module_commits WHERE module_id=$1`, moduleID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.executor(ctx).Query(ctx, fmt.Sprintf(moduleCommitSelect, actorScan("u"))+` WHERE c.module_id=$1 ORDER BY c.sequence DESC LIMIT $2 OFFSET $3`, moduleID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	result := []entities.ModuleCommit{}
	for rows.Next() {
		value, scanErr := scanModuleCommit(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		result = append(result, value)
	}
	return result, total, rows.Err()
}

func (r *EndgeRepository) ModuleCommitSnapshot(ctx context.Context, commitID string) (entities.ModuleCommitSnapshot, error) {
	snapshot := entities.ModuleCommitSnapshot{Folders: []entities.ModuleFolder{}, Documents: []entities.ModuleDocument{}, Resources: []entities.ModuleResource{}}
	read := func(query string, each func([]byte) error) error {
		rows, err := r.executor(ctx).Query(ctx, query, commitID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			if err = rows.Scan(&raw); err != nil {
				return err
			}
			if err = each(raw); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err := read(`SELECT snapshot FROM module_commit_folders WHERE commit_id=$1 ORDER BY identity`, func(raw []byte) error {
		var value entities.ModuleFolder
		err := json.Unmarshal(raw, &value)
		snapshot.Folders = append(snapshot.Folders, value)
		return err
	}); err != nil {
		return snapshot, err
	}
	if err := read(`SELECT snapshot FROM module_commit_documents WHERE commit_id=$1 ORDER BY document_type,identity`, func(raw []byte) error {
		var value entities.ModuleDocument
		err := json.Unmarshal(raw, &value)
		snapshot.Documents = append(snapshot.Documents, value)
		return err
	}); err != nil {
		return snapshot, err
	}
	err := read(`SELECT snapshot FROM module_commit_resources WHERE commit_id=$1 ORDER BY export_id`, func(raw []byte) error {
		var value entities.ModuleResource
		err := json.Unmarshal(raw, &value)
		snapshot.Resources = append(snapshot.Resources, value)
		return err
	})
	return snapshot, err
}

// Workspace links.

func (r *EndgeRepository) ListWorkspaceModuleLinks(ctx context.Context, workspaceID string) ([]entities.ModuleLink, error) {
	rows, err := r.executor(ctx).Query(ctx, `SELECT m.identity,`+actorScan("u")+`,wm.created_at FROM workspace_modules wm JOIN modules m ON m.id=wm.module_id JOIN service_users u ON u.id=wm.created_by WHERE wm.workspace_id=$1 ORDER BY m.identity`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []entities.ModuleLink{}
	for rows.Next() {
		var value entities.ModuleLink
		var actor []byte
		if err = rows.Scan(&value.ModuleIdentity, &actor, &value.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(actor, &value.CreatedBy)
		result = append(result, value)
	}
	return result, rows.Err()
}

// SetWorkspaceModuleLink connects or disconnects a module. It reports whether the state changed.
func (r *EndgeRepository) SetWorkspaceModuleLink(ctx context.Context, workspaceID, moduleID, actor string, connected bool) (bool, error) {
	var query string
	var args []any
	if connected {
		query, args = `INSERT INTO workspace_modules(workspace_id,module_id,created_by) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, []any{workspaceID, moduleID, actor}
	} else {
		query, args = `DELETE FROM workspace_modules WHERE workspace_id=$1 AND module_id=$2`, []any{workspaceID, moduleID}
	}
	tag, err := r.executor(ctx).Exec(ctx, query, args...)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ReplaceWorkspaceModuleLinks restores the link set of a workspace commit. Unknown
// identities are ignored and reported back.
func (r *EndgeRepository) ReplaceWorkspaceModuleLinks(ctx context.Context, workspaceID string, identities []string, actor string) ([]string, error) {
	if _, err := r.executor(ctx).Exec(ctx, `DELETE FROM workspace_modules WHERE workspace_id=$1 AND module_id NOT IN (SELECT id FROM modules WHERE identity=ANY($2::text[]))`, workspaceID, identities); err != nil {
		return nil, err
	}
	missing := []string{}
	for _, identity := range identities {
		tag, err := r.executor(ctx).Exec(ctx, `INSERT INTO workspace_modules(workspace_id,module_id,created_by) SELECT $1,id,$3 FROM modules WHERE identity=$2 ON CONFLICT DO NOTHING`, workspaceID, identity, actor)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			var exists bool
			if err = r.executor(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM modules WHERE identity=$1)`, identity).Scan(&exists); err != nil {
				return nil, err
			}
			if !exists {
				missing = append(missing, identity)
			}
		}
	}
	return missing, nil
}

// ModuleSubscriberWorkspaces lists workspaces linked to a module with their identities.
func (r *EndgeRepository) ModuleLinkedWorkspaceIDs(ctx context.Context, moduleID string) (map[string]bool, error) {
	rows, err := r.executor(ctx).Query(ctx, `SELECT workspace_id::text FROM workspace_modules WHERE module_id=$1`, moduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

// WorkspaceLinkedToModule reports whether the workspace subscribes to the module.
func (r *EndgeRepository) WorkspaceLinkedToModule(ctx context.Context, workspaceID, moduleID string) (bool, error) {
	var linked bool
	err := r.executor(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_modules WHERE workspace_id=$1 AND module_id=$2)`, workspaceID, moduleID).Scan(&linked)
	return linked, err
}

// TouchWorkspaceForModuleLinks advances the workspace revision so links take part in history.
func (r *EndgeRepository) TouchWorkspaceRevision(ctx context.Context, workspaceID, actor string, expected int) (*entities.Workspace, error) {
	query := `UPDATE workspaces SET updated_by=$2,updated_at=NOW(),revision=revision+1 WHERE id=$1`
	args := []any{workspaceID, actor}
	if expected > 0 {
		query += ` AND revision=$3`
		args = append(args, expected)
	}
	tag, err := r.executor(ctx).Exec(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, ports.ErrModuleConflict
	}
	return r.getWorkspaceByID(ctx, workspaceID)
}

// Transfers.

func (r *EndgeRepository) GetModuleTransfer(ctx context.Context, requestID string) (json.RawMessage, string, error) {
	var result json.RawMessage
	var actor string
	err := r.executor(ctx).QueryRow(ctx, `SELECT result,created_by::text FROM module_transfers WHERE request_id::text=$1`, requestID).Scan(&result, &actor)
	return result, actor, repositoryError(err)
}

func (r *EndgeRepository) InsertModuleTransfer(ctx context.Context, requestID, moduleID, workspaceID, commitID, actor string, result json.RawMessage) error {
	_, err := r.executor(ctx).Exec(ctx, `INSERT INTO module_transfers(request_id,module_id,workspace_id,commit_id,result,created_by) VALUES($1,$2,$3,$4,$5,$6)`, requestID, moduleID, workspaceID, commitID, result, actor)
	return err
}

// ListVisibleWorkspacesForUsage returns workspaces the actor may read.
func (r *EndgeRepository) ListUsageWorkspaces(ctx context.Context, userID string, platform bool) ([]entities.Workspace, error) {
	query := `SELECT w.id::text,w.identity,w.display_name FROM workspaces w WHERE w.deleted_at IS NULL`
	args := []any{}
	if !platform {
		query += ` AND EXISTS(SELECT 1 FROM access_grants g WHERE g.workspace_id=w.id AND g.user_id=$1 AND g.scope_type='workspace')`
		args = append(args, userID)
	}
	rows, err := r.executor(ctx).Query(ctx, query+` ORDER BY w.identity`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []entities.Workspace{}
	for rows.Next() {
		var value entities.Workspace
		if err = rows.Scan(&value.ID, &value.Identity, &value.DisplayName); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func metaOrEmpty(value json.RawMessage) json.RawMessage {
	if len(value) == 0 || string(value) == "null" {
		return json.RawMessage(`{}`)
	}
	return value
}

func nullableJSON(value json.RawMessage) any {
	if len(value) == 0 || string(value) == "null" {
		return nil
	}
	return []byte(value)
}

// moduleWriteError maps unique and foreign-key violations to a catalog conflict.
func moduleWriteError(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "SQLSTATE 23505") || strings.Contains(err.Error(), "SQLSTATE 23503") || strings.Contains(err.Error(), "SQLSTATE 23514") {
		return fmt.Errorf("%w: %v", ports.ErrModuleConflict, err)
	}
	return err
}

// LockModuleRead reads the draft sequence and published commit without locking.
func (r *EndgeRepository) LockModuleRead(ctx context.Context, moduleID string) (int64, *string, error) {
	var sequence int64
	var published *string
	err := r.executor(ctx).QueryRow(ctx, `SELECT change_sequence,head_commit_id::text FROM modules WHERE id=$1`, moduleID).Scan(&sequence, &published)
	return sequence, published, repositoryError(err)
}

// GetWorkspaceRecord reads a workspace by id for usage analysis.
func (r *EndgeRepository) GetWorkspaceRecord(ctx context.Context, workspaceID string) (*entities.Workspace, error) {
	return r.getWorkspaceByID(ctx, workspaceID)
}
