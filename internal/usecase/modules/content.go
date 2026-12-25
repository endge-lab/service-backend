package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/documents"
	"github.com/endge-lab/service-backend/internal/usecase/history"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
	"github.com/google/uuid"
)

// Content owns module documents, folders, resources, artifacts, the live state,
// module history (revisions and commits), workspace links, usage and owner transfer. Catalog metadata and
// legacy SemVer ZIP versions stay in UseCase.
type Content struct {
	catalog   ports.ModuleRepository
	content   ports.ModuleContentRepository
	documents ports.DocumentRepository
	history   *history.Recorder
	tx        ports.TxManager
	assetBase string
}

func NewContent(catalog ports.ModuleRepository, content ports.ModuleContentRepository, documentsRepository ports.DocumentRepository, recorder *history.Recorder, tx ports.TxManager) *Content {
	return &Content{catalog: catalog, content: content, documents: documentsRepository, history: recorder, tx: tx}
}

var exportIDPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidReference reports whether value is a canonical module-identity:entity-identity reference.
func ValidReference(value string) bool {
	moduleIdentity, entity, ok := strings.Cut(value, ":")
	return ok && validIdentity(moduleIdentity) && strings.TrimSpace(entity) == entity && entity != "" && !strings.Contains(entity, ":") && len(entity) <= 160
}

func contentError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ports.ErrNotFound):
		return domainerrors.NotFound("module_entity_not_found", "Module, folder, document, resource or commit not found")
	case errors.Is(err, ports.ErrModuleConflict):
		return domainerrors.Conflict("module_revision_conflict", "Module content changed or conflicts with an existing name; reload and retry")
	default:
		return shared.MapConflict(err)
	}
}

// editableModule authorizes a platform-admin session and returns an active module.
func (c *Content) editableModule(ctx context.Context, identity string) (entities.Module, string, error) {
	actor, err := requirePublisher(ctx)
	if err != nil {
		return entities.Module{}, "", err
	}
	module, err := c.catalog.GetModule(ctx, identity)
	if err != nil {
		return module, actor, contentError(err)
	}
	if module.DeletedAt != nil {
		return module, actor, domainerrors.Conflict("module_archived", "Archived modules are read-only; restore the module first")
	}
	return module, actor, nil
}

// CreateEmpty creates a module card without legacy ZIP versions.
func (c *Content) CreateEmpty(ctx context.Context, value entities.Module) (entities.Module, error) {
	actor, err := requirePublisher(ctx)
	if err != nil {
		return value, err
	}
	if !validIdentity(value.Identity) {
		return value, domainerrors.InvalidInput("module_metadata_invalid", "Module identity must be lowercase kebab-case")
	}
	if err = validate(&value); err != nil {
		return value, err
	}
	value.UpdatedBy = actor
	saved, err := c.catalog.CreateOrRestoreModule(ctx, value)
	return saved, catalogError(err)
}

// State returns the live state of a module with internal documents (platform admin only).
// Subscribed workspaces receive the same state at once (delivered documents only).
func (c *Content) State(ctx context.Context, identity string) (entities.ModuleState, error) {
	if err := requireReader(ctx); err != nil {
		return entities.ModuleState{}, err
	}
	module, err := c.catalog.GetModule(ctx, identity)
	if err != nil {
		return entities.ModuleState{}, contentError(err)
	}
	var result entities.ModuleState
	err = c.tx.WithinReadTransaction(ctx, func(ctx context.Context) error {
		sequence, headID, txErr := c.content.LockModuleRead(ctx, module.ID)
		if txErr != nil {
			return txErr
		}
		current, txErr := c.currentSnapshot(ctx, module)
		if txErr != nil {
			return txErr
		}
		artifacts, txErr := c.content.ListModuleArtifacts(ctx, module.ID)
		if txErr != nil {
			return txErr
		}
		var head *entities.ModuleCommit
		hasChanges := sequence > 0
		if headID != nil {
			commit, commitErr := c.content.GetModuleCommit(ctx, module.ID, *headID, false)
			if commitErr != nil {
				return commitErr
			}
			head = &commit
			hasChanges = sequence > commit.ChangeSequence && contentHash(current) != commit.ContentHash
		}
		result = entities.ModuleState{
			Module: module, Archived: module.DeletedAt != nil, ChangeSequence: sequence,
			LastCommit: head, HasUncommittedChanges: hasChanges,
			Folders: current.Folders, Documents: current.Documents, Resources: current.Resources, Artifacts: artifacts,
		}
		return nil
	})
	return result, contentError(err)
}

// currentSnapshot reads the live state; Delivered marks documents that reach subscribers.
func (c *Content) currentSnapshot(ctx context.Context, module entities.Module) (entities.ModuleCommitSnapshot, error) {
	folders, err := c.content.ListModuleFolders(ctx, module.ID, false)
	if err != nil {
		return entities.ModuleCommitSnapshot{}, err
	}
	docs, err := c.content.ListModuleDocuments(ctx, module.ID, false)
	if err != nil {
		return entities.ModuleCommitSnapshot{}, err
	}
	resources, err := c.content.ListModuleResources(ctx, module.ID, false)
	if err != nil {
		return entities.ModuleCommitSnapshot{}, err
	}
	delivered := deliveredKeys(module.Identity, docs)
	for index := range docs {
		value := delivered[docs[index].Type+":"+docs[index].Identity]
		docs[index].Delivered = &value
	}
	return entities.ModuleCommitSnapshot{Folders: folders, Documents: docs, Resources: resources}, nil
}

// contentHash is deterministic over published content only. Ids, revisions,
// actors and timestamps are excluded so an unchanged republish is detected.
func contentHash(snapshot entities.ModuleCommitSnapshot) string {
	type folder struct {
		Identity, DisplayName string
		Description, Parent   *string
		Meta                  json.RawMessage
	}
	type document struct {
		Type, Identity, DisplayName string
		Description, Folder         *string
		Data, Meta                  any
		Exported, Delivered         bool
	}
	type resource struct {
		ID, Kind, Contract, Label        string
		Description, Folder, Artifact, E *string
		Definition                       any
	}
	payload := struct {
		Folders   []folder
		Documents []document
		Resources []resource
	}{}
	for _, value := range snapshot.Folders {
		payload.Folders = append(payload.Folders, folder{value.Identity, value.DisplayName, value.Description, value.ParentIdentity, canonical(value.Meta)})
	}
	for _, value := range snapshot.Documents {
		payload.Documents = append(payload.Documents, document{value.Type, value.Identity, value.DisplayName, value.Description, value.FolderIdentity, canonicalAny(value.Data), canonicalAny(value.Meta), value.Exported, value.Delivered != nil && *value.Delivered})
	}
	for _, value := range snapshot.Resources {
		payload.Resources = append(payload.Resources, resource{value.ID, value.Kind, value.Contract, value.Label, value.Description, value.FolderIdentity, value.ArtifactID, value.Entrypoint, canonicalAny(value.Definition)})
	}
	sort.Slice(payload.Folders, func(i, j int) bool { return payload.Folders[i].Identity < payload.Folders[j].Identity })
	sort.Slice(payload.Documents, func(i, j int) bool {
		return payload.Documents[i].Type+":"+payload.Documents[i].Identity < payload.Documents[j].Type+":"+payload.Documents[j].Identity
	})
	sort.Slice(payload.Resources, func(i, j int) bool { return payload.Resources[i].ID < payload.Resources[j].ID })
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func canonical(raw json.RawMessage) json.RawMessage {
	value := canonicalAny(raw)
	if value == nil {
		return json.RawMessage(`{}`)
	}
	out, _ := json.Marshal(value)
	return out
}

func canonicalAny(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

// mutate runs fn under the module lock with the optional sequence guard and advances the change sequence.
func (c *Content) mutate(ctx context.Context, module entities.Module, expectedSequence *int64, fn func(context.Context, int64) error) (int64, error) {
	var sequence int64
	err := c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		current, _, err := c.content.LockModule(ctx, module.ID, module.Identity)
		if err != nil {
			return err
		}
		if expectedSequence != nil && *expectedSequence != current {
			return ports.ErrModuleConflict
		}
		if sequence, err = c.content.BumpModuleSequence(ctx, module.ID, &current); err != nil {
			return err
		}
		return fn(ctx, sequence)
	})
	return sequence, contentError(err)
}

// record appends one revision with the full snapshot of the changed entity.
func (c *Content) record(ctx context.Context, moduleID string, value entities.ModuleRevision, snapshot any, actor string) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	value.Snapshot, value.CreatedBy = raw, entities.Actor{ID: actor}
	return c.content.InsertModuleRevision(ctx, moduleID, value)
}

func (c *Content) recordDocument(ctx context.Context, moduleID string, document entities.ModuleDocument, sequence int64, operation string, origin *string, actor string) error {
	return c.record(ctx, moduleID, entities.ModuleRevision{
		ChangeSequence: sequence, Kind: "document", Type: document.Type, EntityID: document.ID, Identity: document.Identity,
		DisplayName: document.DisplayName, Revision: document.Revision, Operation: operation, OriginWorkspace: origin,
	}, document, actor)
}

func (c *Content) recordFolder(ctx context.Context, moduleID string, folder entities.ModuleFolder, sequence int64, operation, actor string) error {
	return c.record(ctx, moduleID, entities.ModuleRevision{
		ChangeSequence: sequence, Kind: "folder", EntityID: folder.ID, Identity: folder.Identity,
		DisplayName: folder.DisplayName, Revision: folder.Revision, Operation: operation,
	}, folder, actor)
}

func (c *Content) recordResource(ctx context.Context, moduleID string, resource entities.ModuleResource, sequence int64, operation, actor string) error {
	return c.record(ctx, moduleID, entities.ModuleRevision{
		ChangeSequence: sequence, Kind: "resource", EntityID: resource.ID, Identity: resource.ID,
		DisplayName: resource.Label, Revision: resource.Revision, Operation: operation,
	}, resource, actor)
}

// folderChildren lists the direct children of a folder as revision keys.
func (c *Content) folderChildren(ctx context.Context, moduleID, folder string) ([]entities.ModuleRevision, error) {
	result := []entities.ModuleRevision{}
	folders, err := c.content.ListModuleFolders(ctx, moduleID, false)
	if err != nil {
		return nil, err
	}
	for _, item := range folders {
		if item.ParentIdentity != nil && *item.ParentIdentity == folder {
			result = append(result, entities.ModuleRevision{Kind: "folder", Identity: item.Identity})
		}
	}
	docs, err := c.content.ListModuleDocuments(ctx, moduleID, false)
	if err != nil {
		return nil, err
	}
	for _, item := range docs {
		if item.FolderIdentity != nil && *item.FolderIdentity == folder {
			result = append(result, entities.ModuleRevision{Kind: "document", Type: item.Type, Identity: item.Identity})
		}
	}
	resources, err := c.content.ListModuleResources(ctx, moduleID, false)
	if err != nil {
		return nil, err
	}
	for _, item := range resources {
		if item.FolderIdentity != nil && *item.FolderIdentity == folder {
			result = append(result, entities.ModuleRevision{Kind: "resource", Identity: item.ID})
		}
	}
	return result, nil
}

// recordCurrent re-reads an entity and records its current state.
func (c *Content) recordCurrent(ctx context.Context, module entities.Module, key entities.ModuleRevision, sequence int64, operation, actor string) error {
	switch key.Kind {
	case "folder":
		folder, err := c.content.GetModuleFolder(ctx, module.ID, key.Identity)
		if err != nil {
			return err
		}
		return c.recordFolder(ctx, module.ID, folder, sequence, operation, actor)
	case "resource":
		resource, err := c.content.GetModuleResource(ctx, module.ID, key.Identity)
		if err != nil {
			return err
		}
		return c.recordResource(ctx, module.ID, resource, sequence, operation, actor)
	default:
		document, err := c.content.GetModuleDocument(ctx, module.ID, key.Type, key.Identity)
		if err != nil {
			return err
		}
		document.ModuleIdentity = module.Identity
		return c.recordDocument(ctx, module.ID, document, sequence, operation, nil, actor)
	}
}

// CreateDocument creates a module document with the workspace document contract.
func (c *Content) CreateDocument(ctx context.Context, identity, kind string, raw json.RawMessage) (entities.ModuleDocument, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleDocument{}, err
	}
	input, err := decodeObject(raw)
	if err != nil {
		return entities.ModuleDocument{}, err
	}
	exported, _ := input["exported"].(bool)
	delete(input, "exported")
	base, err := documents.ModuleDocumentInput(kind, input, actor)
	if err != nil {
		return entities.ModuleDocument{}, err
	}
	if strings.Contains(base.Identity, ":") {
		return entities.ModuleDocument{}, domainerrors.InvalidInput("module_document_identity_invalid", "Document identity inside a module must not contain ':'")
	}
	value := entities.ModuleDocument{Document: base, ModuleIdentity: module.Identity, Exported: exported}
	var result entities.ModuleDocument
	_, err = c.mutate(ctx, module, nil, func(ctx context.Context, sequence int64) error {
		folderID, txErr := c.content.ResolveModuleFolder(ctx, module.ID, value.FolderIdentity)
		if txErr != nil {
			return txErr
		}
		if result, txErr = c.content.InsertModuleDocument(ctx, module.ID, value, folderID); txErr != nil {
			return txErr
		}
		result.ModuleIdentity = module.Identity
		return c.recordDocument(ctx, module.ID, result, sequence, "create", nil, actor)
	})
	return result, err
}

// PatchDocument updates, deletes (deleted=true) or restores a module document with If-Match.
func (c *Content) PatchDocument(ctx context.Context, identity, kind, documentIdentity string, raw json.RawMessage, expected int) (entities.ModuleDocument, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleDocument{}, err
	}
	patch, err := decodeObject(raw)
	if err != nil {
		return entities.ModuleDocument{}, err
	}
	if expected <= 0 {
		return entities.ModuleDocument{}, shared.PreconditionRequired()
	}
	var result entities.ModuleDocument
	_, err = c.mutate(ctx, module, nil, func(ctx context.Context, sequence int64) error {
		existing, txErr := c.content.GetModuleDocument(ctx, module.ID, kind, documentIdentity)
		if txErr != nil {
			return txErr
		}
		if existing.Revision != expected {
			return ports.ErrModuleConflict
		}
		operation := "update"
		next := existing
		if exported, ok := patch["exported"].(bool); ok {
			next.Exported = exported
			delete(patch, "exported")
		}
		if deleted, ok := patch["deleted"].(bool); ok {
			if flagErr := requireFlags(ctx, false, deleted); flagErr != nil {
				return flagErr
			}
			delete(patch, "deleted")
			now := time.Now().UTC()
			if deleted && existing.DeletedAt == nil {
				next.DeletedAt, next.Active, operation = &now, false, "delete"
			} else if !deleted && existing.DeletedAt != nil {
				next.DeletedAt, next.Active, operation = nil, true, "restore"
			}
		}
		if len(patch) > 0 {
			if identityValue, ok := patch["identity"].(string); ok && strings.Contains(identityValue, ":") {
				return domainerrors.InvalidInput("module_document_identity_invalid", "Document identity inside a module must not contain ':'")
			}
			base, _, patchErr := documents.ModuleDocumentPatch(next.Document, patch, actor)
			if patchErr != nil {
				return patchErr
			}
			next.Document = base
		}
		next.UpdatedBy = entities.Actor{ID: actor}
		folderID, txErr := c.content.ResolveModuleFolder(ctx, module.ID, next.FolderIdentity)
		if txErr != nil {
			return txErr
		}
		if result, txErr = c.content.UpdateModuleDocument(ctx, module.ID, next, expected, folderID); txErr != nil {
			return txErr
		}
		result.ModuleIdentity = module.Identity
		return c.recordDocument(ctx, module.ID, result, sequence, operation, nil, actor)
	})
	return result, err
}

// DocumentHistory lists revisions of a module document, including carried-over workspace history.
func (c *Content) DocumentHistory(ctx context.Context, identity, kind, documentIdentity string) ([]entities.ModuleRevision, error) {
	if err := requireReader(ctx); err != nil {
		return nil, err
	}
	module, err := c.catalog.GetModule(ctx, identity)
	if err != nil {
		return nil, contentError(err)
	}
	document, err := c.content.GetModuleDocument(ctx, module.ID, kind, documentIdentity)
	if err != nil {
		return nil, contentError(err)
	}
	items, _, err := c.content.ListModuleRevisions(ctx, module.ID, entities.ModuleRevisionFilter{Kind: "document", Type: kind, EntityID: document.ID, Limit: 200})
	return items, err
}

// SaveFolder creates (expected=0) or updates a module folder. Moving or renaming a
// folder never changes document references: they use module:entity identities.
func (c *Content) SaveFolder(ctx context.Context, identity string, value entities.ModuleFolder, expected int, deleted bool) (entities.ModuleFolder, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return value, err
	}
	if err = requireFlags(ctx, false, deleted); err != nil {
		return value, err
	}
	value.Identity, value.DisplayName = strings.TrimSpace(value.Identity), strings.TrimSpace(value.DisplayName)
	if value.Identity == "" || len(value.Identity) > 160 || strings.Contains(value.Identity, ":") || value.DisplayName == "" || utf8.RuneCountInString(value.DisplayName) > 160 {
		return value, domainerrors.InvalidInput("module_folder_invalid", "Folder identity and displayName are required")
	}
	var result entities.ModuleFolder
	_, err = c.mutate(ctx, module, nil, func(ctx context.Context, sequence int64) error {
		operation := "create"
		var moved []entities.ModuleRevision
		parentID, txErr := c.content.ResolveModuleFolder(ctx, module.ID, value.ParentIdentity)
		if txErr != nil {
			return domainerrors.InvalidInput("module_folder_parent_invalid", "Parent folder must be an active folder of the same module")
		}
		value.UpdatedBy = entities.Actor{ID: actor}
		if expected == 0 {
			value.ID = uuid.NewString()
		} else {
			existing, getErr := c.content.GetModuleFolder(ctx, module.ID, value.ID)
			if getErr != nil {
				return getErr
			}
			if existing.Revision != expected {
				return ports.ErrModuleConflict
			}
			value.ID = existing.ID
			if value.Meta == nil {
				value.Meta = existing.Meta
			}
			if parentID != nil {
				if *parentID == existing.ID {
					return domainerrors.InvalidInput("module_folder_cycle", "Folder cannot be its own parent")
				}
				cycle, cycleErr := c.content.ModuleFolderWouldCycle(ctx, module.ID, existing.ID, *parentID)
				if cycleErr != nil {
					return cycleErr
				}
				if cycle {
					return domainerrors.InvalidInput("module_folder_cycle", "Folder parent would create a cycle")
				}
			}
			operation = "update"
			if deleted {
				operation = "delete"
				now := time.Now().UTC()
				value.DeletedAt = &now
				oldParent, resolveErr := c.content.ResolveModuleFolder(ctx, module.ID, existing.ParentIdentity)
				if resolveErr != nil {
					return resolveErr
				}
				if moved, txErr = c.folderChildren(ctx, module.ID, existing.Identity); txErr != nil {
					return txErr
				}
				if moveErr := c.content.MoveModuleFolderChildren(ctx, module.ID, existing.ID, oldParent, actor); moveErr != nil {
					return moveErr
				}
				parentID = oldParent
			}
		}
		if result, txErr = c.content.UpsertModuleFolder(ctx, module.ID, value, parentID, expected); txErr != nil {
			return txErr
		}
		if txErr = c.recordFolder(ctx, module.ID, result, sequence, operation, actor); txErr != nil {
			return txErr
		}
		// Children moved up by a folder deletion are part of the same change.
		for _, child := range moved {
			if txErr = c.recordCurrent(ctx, module, child, sequence, "update", actor); txErr != nil {
				return txErr
			}
		}
		return nil
	})
	return result, err
}

// SaveResource creates (expected=0) or updates an exported runtime resource.
func (c *Content) SaveResource(ctx context.Context, identity string, value entities.ModuleResource, expected int, deleted bool) (entities.ModuleResource, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return value, err
	}
	if err = requireFlags(ctx, false, deleted); err != nil {
		return value, err
	}
	if !deleted {
		if err = validateResource(&value); err != nil {
			return value, err
		}
	}
	var result entities.ModuleResource
	_, err = c.mutate(ctx, module, nil, func(ctx context.Context, sequence int64) error {
		operation := "create"
		if expected > 0 {
			operation = "update"
			existing, getErr := c.content.GetModuleResource(ctx, module.ID, value.ID)
			if getErr != nil {
				return getErr
			}
			if existing.Revision != expected {
				return ports.ErrModuleConflict
			}
			if deleted {
				operation = "delete"
				now := time.Now().UTC()
				existing.DeletedAt = &now
				value = existing
			}
		}
		if value.ArtifactID != nil && !deleted {
			artifact, getErr := c.content.GetModuleArtifact(ctx, module.ID, *value.ArtifactID, false)
			if getErr != nil {
				return domainerrors.InvalidInput("module_resource_artifact_invalid", "Artifact does not belong to this module")
			}
			if !artifactDeclares(artifact.Manifest, value) {
				return domainerrors.WithDetails(domainerrors.InvalidInput("module_resource_contract_mismatch", "Artifact manifest does not declare this export with the same kind, contract and entrypoint"), map[string]any{"export": value.ID})
			}
		}
		var txErr error
		if result, txErr = c.content.SaveModuleResource(ctx, module.ID, value, expected, actor); txErr != nil {
			return txErr
		}
		return c.recordResource(ctx, module.ID, result, sequence, operation, actor)
	})
	return result, err
}

func artifactDeclares(manifest entities.ModuleArtifactManifest, resource entities.ModuleResource) bool {
	for _, item := range manifest.Exports {
		if item.Kind == resource.Kind && item.Contract == resource.Contract && resource.Entrypoint != nil && item.Entrypoint == *resource.Entrypoint {
			return true
		}
	}
	return false
}

func validateResource(value *entities.ModuleResource) error {
	value.Label = strings.TrimSpace(value.Label)
	if !exportIDPattern.MatchString(value.ID) || len(value.ID) > 128 || value.Label == "" || utf8.RuneCountInString(value.Label) > 160 {
		return domainerrors.InvalidInput("module_resource_invalid", "Resource id must be kebab-case and label is required")
	}
	switch value.Kind {
	case entities.ModuleResourceRenderer:
		primitive := strings.TrimPrefix(value.Contract, entities.ModuleContractRendererPrefix)
		if primitive == value.Contract || !rendererPrimitivePattern.MatchString(primitive) {
			return domainerrors.InvalidInput("module_resource_contract_invalid", "Renderer contract must be sfc-renderer:<Primitive>")
		}
		if value.ArtifactID == nil || value.Entrypoint == nil || len(value.Definition) > 0 {
			return domainerrors.InvalidInput("module_resource_delivery_invalid", "A renderer is delivered by a code artifact entrypoint")
		}
	case entities.ModuleResourceTimelinePreset:
		if value.Contract != entities.ModuleContractTimelinePreset {
			return domainerrors.InvalidInput("module_resource_contract_invalid", "Timeline preset contract must be timeline-preset")
		}
		if (value.ArtifactID == nil) == (len(value.Definition) == 0) {
			return domainerrors.InvalidInput("module_resource_delivery_invalid", "A Timeline preset needs either a declarative definition or a code entrypoint")
		}
		if len(value.Definition) > 0 {
			if err := validateDeclarativePreset(value.Definition); err != nil {
				return domainerrors.InvalidInput("module_resource_definition_invalid", err.Error())
			}
		}
	default:
		return domainerrors.InvalidInput("module_resource_kind_invalid", "Resource kind must be renderer or timeline-preset")
	}
	if (value.ArtifactID == nil) != (value.Entrypoint == nil) {
		return domainerrors.InvalidInput("module_resource_delivery_invalid", "artifactId and entrypoint are set together")
	}
	return nil
}

// Commit records a named checkpoint with a full snapshot of the live state.
// Subscribers are not affected: they already see the live state. A repeated
// commit without changes since the last one returns it with created=false.
func (c *Content) Commit(ctx context.Context, identity string, expectedSequence int64, message string) (entities.ModuleCommit, bool, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleCommit{}, false, err
	}
	if err = requireFlags(ctx, true, false); err != nil {
		return entities.ModuleCommit{}, false, err
	}
	message = strings.TrimSpace(message)
	if message == "" || utf8.RuneCountInString(message) > 2000 {
		return entities.ModuleCommit{}, false, domainerrors.InvalidInput("module_commit_message_invalid", "Commit message is required")
	}
	var result entities.ModuleCommit
	created := false
	err = c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		current, headID, txErr := c.content.LockModule(ctx, module.ID, module.Identity)
		if txErr != nil {
			return txErr
		}
		if current != expectedSequence {
			return ports.ErrModuleConflict
		}
		snapshot, txErr := c.currentSnapshot(ctx, module)
		if txErr != nil {
			return txErr
		}
		hash := contentHash(snapshot)
		if headID != nil {
			existing, getErr := c.content.GetModuleCommit(ctx, module.ID, *headID, false)
			if getErr != nil {
				return getErr
			}
			if existing.ContentHash == hash {
				result = existing
				return nil
			}
		}
		result, txErr = c.content.InsertModuleCommit(ctx, module.ID, entities.ModuleCommit{
			ID: uuid.NewString(), ParentCommitID: headID, ChangeSequence: current, Message: message,
			Operation: "commit", ContentHash: hash, CreatedBy: entities.Actor{ID: actor},
		}, snapshot)
		created = txErr == nil
		return txErr
	})
	return result, created, contentError(err)
}

// Commits lists module history newest first.
func (c *Content) Commits(ctx context.Context, identity string, limit, offset int) ([]entities.ModuleCommit, int, error) {
	module, err := c.readableModule(ctx, identity)
	if err != nil {
		return nil, 0, err
	}
	values, total, err := c.content.ListModuleCommits(ctx, module.ID, limit, offset)
	return values, total, contentError(err)
}

// readableModule allows platform admins to read history; other users see only
// commit metadata through the subscriber-facing APIs.
func (c *Content) readableModule(ctx context.Context, identity string) (entities.Module, error) {
	if err := requireReader(ctx); err != nil {
		return entities.Module{}, err
	}
	module, err := c.catalog.GetModule(ctx, identity)
	return module, contentError(err)
}

// CommitDiff compares a commit with another commit (default: its parent).
func (c *Content) CommitDiff(ctx context.Context, identity, commitID, againstID string) (entities.ModuleCommitDiff, error) {
	module, err := c.readableModule(ctx, identity)
	if err != nil {
		return entities.ModuleCommitDiff{}, err
	}
	commit, err := c.content.GetModuleCommit(ctx, module.ID, commitID, true)
	if err != nil {
		return entities.ModuleCommitDiff{}, contentError(err)
	}
	before := entities.ModuleCommitSnapshot{}
	var base *entities.ModuleCommit
	if againstID == "" && commit.ParentCommitID != nil {
		againstID = *commit.ParentCommitID
	}
	if againstID != "" {
		parent, parentErr := c.content.GetModuleCommit(ctx, module.ID, againstID, true)
		if parentErr != nil {
			return entities.ModuleCommitDiff{}, contentError(parentErr)
		}
		before, base = *parent.Snapshot, &parent
	}
	changes, entries := diffSnapshots(before, *commit.Snapshot)
	commit.Changes = changes
	return entities.ModuleCommitDiff{Commit: commit, Base: base, Changes: changes, Entries: entries}, nil
}

func diffSnapshots(before, after entities.ModuleCommitSnapshot) ([]entities.ModuleCommitChange, []entities.ModuleDiffEntry) {
	changes := []entities.ModuleCommitChange{}
	entries := []entities.ModuleDiffEntry{}
	oldDocs := map[string]entities.ModuleDocument{}
	for _, value := range before.Documents {
		oldDocs[value.Type+":"+value.Identity] = value
	}
	newDocs := map[string]bool{}
	for _, value := range after.Documents {
		key := value.Type + ":" + value.Identity
		newDocs[key] = true
		previous, exists := oldDocs[key]
		operation := "create"
		if exists {
			if contentHash(entities.ModuleCommitSnapshot{Documents: []entities.ModuleDocument{previous}}) == contentHash(entities.ModuleCommitSnapshot{Documents: []entities.ModuleDocument{value}}) {
				continue
			}
			operation = "update"
		}
		changes = append(changes, entities.ModuleCommitChange{Kind: "document", Type: value.Type, Identity: value.Identity, Operation: operation})
		entry := entities.ModuleDiffEntry{Kind: "document", Type: value.Type, Identity: value.Identity, Operation: operation, After: value.Data}
		if exists {
			entry.Before = previous.Data
		}
		entries = append(entries, entry)
	}
	for key, value := range oldDocs {
		if !newDocs[key] {
			changes = append(changes, entities.ModuleCommitChange{Kind: "document", Type: value.Type, Identity: value.Identity, Operation: "delete"})
			entries = append(entries, entities.ModuleDiffEntry{Kind: "document", Type: value.Type, Identity: value.Identity, Operation: "delete", Before: value.Data})
		}
	}
	oldResources := map[string]entities.ModuleResource{}
	for _, value := range before.Resources {
		oldResources[value.ID] = value
	}
	seen := map[string]bool{}
	for _, value := range after.Resources {
		seen[value.ID] = true
		previous, exists := oldResources[value.ID]
		if exists && contentHash(entities.ModuleCommitSnapshot{Resources: []entities.ModuleResource{previous}}) == contentHash(entities.ModuleCommitSnapshot{Resources: []entities.ModuleResource{value}}) {
			continue
		}
		operation := map[bool]string{true: "update", false: "create"}[exists]
		changes = append(changes, entities.ModuleCommitChange{Kind: "resource", Identity: value.ID, Operation: operation})
		entry := entities.ModuleDiffEntry{Kind: "resource", Identity: value.ID, Operation: operation, After: mustJSON(value)}
		if exists {
			entry.Before = mustJSON(previous)
		}
		entries = append(entries, entry)
	}
	for id := range oldResources {
		if !seen[id] {
			changes = append(changes, entities.ModuleCommitChange{Kind: "resource", Identity: id, Operation: "delete"})
			entries = append(entries, entities.ModuleDiffEntry{Kind: "resource", Identity: id, Operation: "delete", Before: mustJSON(oldResources[id])})
		}
	}
	oldFolders := map[string]bool{}
	for _, value := range before.Folders {
		oldFolders[value.Identity] = true
	}
	for _, value := range after.Folders {
		if !oldFolders[value.Identity] {
			changes = append(changes, entities.ModuleCommitChange{Kind: "folder", Identity: value.Identity, Operation: "create"})
		}
		delete(oldFolders, value.Identity)
	}
	for identity := range oldFolders {
		changes = append(changes, entities.ModuleCommitChange{Kind: "folder", Identity: identity, Operation: "delete"})
	}
	sort.SliceStable(changes, func(i, j int) bool {
		return changes[i].Kind+changes[i].Type+changes[i].Identity < changes[j].Kind+changes[j].Type+changes[j].Identity
	})
	return changes, entries
}

// RestoreCommit returns the live state to the content of a commit. Every affected
// entity gets a restore revision, subscribers see the restored state at once and
// a restore commit marks the point; the restore itself can be undone the same way.
func (c *Content) RestoreCommit(ctx context.Context, identity, commitID string, expectedSequence int64) (entities.ModuleCommit, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleCommit{}, err
	}
	if err = requireFlags(ctx, true, true); err != nil {
		return entities.ModuleCommit{}, err
	}
	var result entities.ModuleCommit
	err = c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		current, headID, txErr := c.content.LockModule(ctx, module.ID, module.Identity)
		if txErr != nil {
			return txErr
		}
		if current != expectedSequence {
			return ports.ErrModuleConflict
		}
		source, txErr := c.content.GetModuleCommit(ctx, module.ID, commitID, true)
		if txErr != nil {
			return txErr
		}
		before, txErr := c.currentSnapshot(ctx, module)
		if txErr != nil {
			return txErr
		}
		if txErr = c.content.ReplaceModuleState(ctx, module.ID, actor, *source.Snapshot); txErr != nil {
			return txErr
		}
		sequence, txErr := c.content.BumpModuleSequence(ctx, module.ID, &current)
		if txErr != nil {
			return txErr
		}
		// Record every entity that was live before or is live after the restore.
		touched := map[string]entities.ModuleRevision{}
		collect := func(snapshot entities.ModuleCommitSnapshot) {
			for _, item := range snapshot.Folders {
				touched["folder:"+item.Identity] = entities.ModuleRevision{Kind: "folder", Identity: item.Identity}
			}
			for _, item := range snapshot.Documents {
				touched["document:"+item.Type+":"+item.Identity] = entities.ModuleRevision{Kind: "document", Type: item.Type, Identity: item.Identity}
			}
			for _, item := range snapshot.Resources {
				touched["resource:"+item.ID] = entities.ModuleRevision{Kind: "resource", Identity: item.ID}
			}
		}
		collect(before)
		collect(*source.Snapshot)
		keys := make([]string, 0, len(touched))
		for key := range touched {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if recordErr := c.recordCurrent(ctx, module, touched[key], sequence, "restore", actor); recordErr != nil {
				return recordErr
			}
		}
		restored, txErr := c.currentSnapshot(ctx, module)
		if txErr != nil {
			return txErr
		}
		result, txErr = c.content.InsertModuleCommit(ctx, module.ID, entities.ModuleCommit{
			ID: uuid.NewString(), ParentCommitID: headID, ChangeSequence: sequence,
			Message: "Restore commit " + strings.TrimSpace(strconvSequence(source.Sequence)), Operation: "restore",
			RestoredFromID: &source.ID, ContentHash: contentHash(restored), CreatedBy: entities.Actor{ID: actor},
		}, restored)
		return txErr
	})
	return result, contentError(err)
}

// Revisions lists the module history newest first (platform admin only).
func (c *Content) Revisions(ctx context.Context, identity string, filter entities.ModuleRevisionFilter) ([]entities.ModuleRevision, int, error) {
	module, err := c.readableModule(ctx, identity)
	if err != nil {
		return nil, 0, err
	}
	items, total, err := c.content.ListModuleRevisions(ctx, module.ID, filter)
	return items, total, contentError(err)
}

// RestoreRevision returns one document, folder or resource to the state of a
// revision, including a deleted one, and records the restore as a new revision.
func (c *Content) RestoreRevision(ctx context.Context, identity, revisionID string, expectedSequence int64) (entities.ModuleRevision, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleRevision{}, err
	}
	if err = requireFlags(ctx, true, true); err != nil {
		return entities.ModuleRevision{}, err
	}
	var result entities.ModuleRevision
	_, err = c.mutate(ctx, module, &expectedSequence, func(ctx context.Context, sequence int64) error {
		revision, txErr := c.content.GetModuleRevision(ctx, module.ID, revisionID)
		if txErr != nil {
			return txErr
		}
		switch revision.Kind {
		case "document":
			txErr = c.restoreDocument(ctx, module, revision, actor)
		case "folder":
			txErr = c.restoreFolder(ctx, module, revision, actor)
		case "resource":
			txErr = c.restoreResource(ctx, module, revision, actor)
		default:
			txErr = domainerrors.InvalidInput("module_revision_invalid", "Unknown revision kind")
		}
		if txErr != nil {
			return txErr
		}
		key := entities.ModuleRevision{Kind: revision.Kind, Type: revision.Type, Identity: revision.Identity}
		if revision.Kind != "resource" {
			key.Identity = revisionIdentity(revision)
		}
		if txErr = c.recordCurrent(ctx, module, key, sequence, "restore", actor); txErr != nil {
			return txErr
		}
		items, _, listErr := c.content.ListModuleRevisions(ctx, module.ID, entities.ModuleRevisionFilter{Kind: revision.Kind, Type: revision.Type, EntityID: revision.EntityID, Limit: 1})
		if listErr != nil || len(items) == 0 {
			return listErr
		}
		result = items[0]
		return nil
	})
	return result, err
}

// revisionIdentity is the identity an entity has after restoring the revision (it may have been renamed since).
func revisionIdentity(revision entities.ModuleRevision) string {
	var snapshot struct {
		Identity string `json:"identity"`
	}
	_ = json.Unmarshal(revision.Snapshot, &snapshot)
	if snapshot.Identity != "" {
		return snapshot.Identity
	}
	return revision.Identity
}

func (c *Content) restoreDocument(ctx context.Context, module entities.Module, revision entities.ModuleRevision, actor string) error {
	var target entities.ModuleDocument
	if err := json.Unmarshal(revision.Snapshot, &target); err != nil || target.ID == "" {
		return domainerrors.InvalidInput("module_revision_invalid", "Revision snapshot is not a module document")
	}
	docs, err := c.content.ListModuleDocuments(ctx, module.ID, true)
	if err != nil {
		return err
	}
	var existing *entities.ModuleDocument
	for index := range docs {
		if docs[index].ID == target.ID {
			existing = &docs[index]
		}
	}
	if existing == nil {
		return ports.ErrNotFound
	}
	next := *existing
	next.Identity, next.DisplayName, next.Description = target.Identity, target.DisplayName, target.Description
	next.Data, next.Meta, next.Exported = target.Data, target.Meta, target.Exported
	next.DeletedAt, next.Active = target.DeletedAt, target.DeletedAt == nil
	next.FolderIdentity = target.FolderIdentity
	next.UpdatedBy = entities.Actor{ID: actor}
	folderID, err := c.content.ResolveModuleFolder(ctx, module.ID, next.FolderIdentity)
	if err != nil {
		// The folder is gone: the document returns to the module root.
		next.FolderIdentity, folderID = nil, nil
	}
	_, err = c.content.UpdateModuleDocument(ctx, module.ID, next, existing.Revision, folderID)
	return err
}

func (c *Content) restoreFolder(ctx context.Context, module entities.Module, revision entities.ModuleRevision, actor string) error {
	var target entities.ModuleFolder
	if err := json.Unmarshal(revision.Snapshot, &target); err != nil || target.ID == "" {
		return domainerrors.InvalidInput("module_revision_invalid", "Revision snapshot is not a module folder")
	}
	folders, err := c.content.ListModuleFolders(ctx, module.ID, true)
	if err != nil {
		return err
	}
	var existing *entities.ModuleFolder
	for index := range folders {
		if folders[index].ID == target.ID {
			existing = &folders[index]
		}
	}
	if existing == nil {
		return ports.ErrNotFound
	}
	parentID, err := c.content.ResolveModuleFolder(ctx, module.ID, target.ParentIdentity)
	if err != nil || (parentID != nil && *parentID == existing.ID) {
		target.ParentIdentity, parentID = nil, nil
	}
	if parentID != nil {
		if cycle, cycleErr := c.content.ModuleFolderWouldCycle(ctx, module.ID, existing.ID, *parentID); cycleErr != nil || cycle {
			target.ParentIdentity, parentID = nil, nil
		}
	}
	target.UpdatedBy = entities.Actor{ID: actor}
	_, err = c.content.UpsertModuleFolder(ctx, module.ID, target, parentID, existing.Revision)
	return err
}

func (c *Content) restoreResource(ctx context.Context, module entities.Module, revision entities.ModuleRevision, actor string) error {
	var target entities.ModuleResource
	if err := json.Unmarshal(revision.Snapshot, &target); err != nil || target.ID == "" {
		return domainerrors.InvalidInput("module_revision_invalid", "Revision snapshot is not a module resource")
	}
	existing, err := c.content.GetModuleResource(ctx, module.ID, target.ID)
	if err != nil {
		return err
	}
	if _, folderErr := c.content.ResolveModuleFolder(ctx, module.ID, target.FolderIdentity); folderErr != nil {
		target.FolderIdentity = nil
	}
	_, err = c.content.SaveModuleResource(ctx, module.ID, target, existing.Revision, actor)
	return err
}

func strconvSequence(value int64) string {
	raw, _ := json.Marshal(value)
	return "#" + string(raw)
}

// Exports summarizes public entry points of a module state or commit snapshot.
func Exports(moduleIdentity string, snapshot entities.ModuleCommitSnapshot) []entities.ModuleExportSummary {
	result := []entities.ModuleExportSummary{}
	for _, document := range snapshot.Documents {
		if document.Exported {
			result = append(result, entities.ModuleExportSummary{Reference: moduleIdentity + ":" + document.Identity, Kind: document.Type, Label: document.DisplayName})
		}
	}
	for _, resource := range snapshot.Resources {
		result = append(result, entities.ModuleExportSummary{Reference: moduleIdentity + ":" + resource.ID, Kind: resource.Kind, Contract: resource.Contract, Label: resource.Label})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Kind+result[i].Reference < result[j].Kind+result[j].Reference })
	return result
}

// Catalog lists catalog cards with public export summaries of the live state. Sources are never included.
func (c *Content) Catalog(ctx context.Context, deleted bool) ([]entities.ModuleCatalogItem, error) {
	if deleted {
		if err := requireReader(ctx); err != nil {
			return nil, err
		}
	} else if _, err := shared.Actor(ctx); err != nil {
		return nil, err
	}
	values, err := c.catalog.ListModules(ctx, deleted)
	if err != nil {
		return nil, err
	}
	result := make([]entities.ModuleCatalogItem, 0, len(values))
	for _, value := range values {
		item, itemErr := c.catalogItem(ctx, value)
		if itemErr != nil {
			return nil, itemErr
		}
		result = append(result, item)
	}
	return result, nil
}

func (c *Content) catalogItem(ctx context.Context, value entities.Module) (entities.ModuleCatalogItem, error) {
	item := entities.ModuleCatalogItem{Module: value, Archived: value.DeletedAt != nil, Exports: []entities.ModuleExportSummary{}}
	_, headID, err := c.content.LockModuleRead(ctx, value.ID)
	if err != nil {
		return item, err
	}
	current, err := c.currentSnapshot(ctx, value)
	if err != nil {
		return item, err
	}
	item.Exports = Exports(value.Identity, current)
	if headID != nil {
		commit, commitErr := c.content.GetModuleCommit(ctx, value.ID, *headID, false)
		if commitErr != nil {
			return item, commitErr
		}
		item.LastCommit = &entities.ModuleCommitRef{ID: commit.ID, Sequence: commit.Sequence, CreatedAt: commit.CreatedAt}
	}
	return item, nil
}

// CatalogItem returns one catalog card.
func (c *Content) CatalogItem(ctx context.Context, identity string) (entities.ModuleCatalogItem, error) {
	if _, err := shared.Actor(ctx); err != nil {
		return entities.ModuleCatalogItem{}, err
	}
	value, err := c.catalog.GetModule(ctx, identity)
	if err == nil && value.DeletedAt != nil {
		if adminErr := requireReader(ctx); adminErr != nil {
			err = ports.ErrNotFound
		}
	}
	if err != nil {
		return entities.ModuleCatalogItem{}, contentError(err)
	}
	return c.catalogItem(ctx, value)
}

func containsString(values []string, value string) bool { return slices.Contains(values, value) }

func mustJSON(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }

// decodeObject reads a JSON object body; numbers keep the shared document contract.
func decodeObject(raw json.RawMessage) (map[string]any, error) {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return nil, domainerrors.InvalidInput("invalid_json", "Request body must be a JSON object")
	}
	return value, nil
}

// Documents lists module-owned documents without loading artifacts or unrelated history.
func (c *Content) Documents(ctx context.Context, identity string, includeDeleted bool) ([]entities.ModuleDocument, error) {
	m, err := c.readableModule(ctx, identity)
	if err != nil {
		return nil, err
	}
	items, err := c.content.ListModuleDocuments(ctx, m.ID, includeDeleted)
	return items, contentError(err)
}

// Document returns a single module-local document, including its current revision.
func (c *Content) Document(ctx context.Context, identity, kind, document string) (entities.ModuleDocument, error) {
	m, err := c.readableModule(ctx, identity)
	if err != nil {
		return entities.ModuleDocument{}, err
	}
	item, err := c.content.GetModuleDocument(ctx, m.ID, kind, document)
	item.ModuleIdentity = m.Identity
	return item, contentError(err)
}

// Revision returns one snapshot scoped to its module.
func (c *Content) Revision(ctx context.Context, identity, id string) (entities.ModuleRevision, error) {
	m, err := c.readableModule(ctx, identity)
	if err != nil {
		return entities.ModuleRevision{}, err
	}
	item, err := c.content.GetModuleRevision(ctx, m.ID, id)
	return item, contentError(err)
}
