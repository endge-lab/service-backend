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

// Content owns module documents, folders, resources, artifacts, publication,
// module history, workspace links, usage and owner transfer. Catalog metadata and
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

// State returns the editable draft of a module (platform admin only).
func (c *Content) State(ctx context.Context, identity string) (entities.ModuleDraftState, error) {
	if _, err := requirePublisher(ctx); err != nil {
		return entities.ModuleDraftState{}, err
	}
	module, err := c.catalog.GetModule(ctx, identity)
	if err != nil {
		return entities.ModuleDraftState{}, contentError(err)
	}
	var result entities.ModuleDraftState
	err = c.tx.WithinReadTransaction(ctx, func(ctx context.Context) error {
		sequence, publishedID, txErr := c.content.LockModuleRead(ctx, module.ID)
		if txErr != nil {
			return txErr
		}
		draft, txErr := c.draftSnapshot(ctx, module.ID, nil)
		if txErr != nil {
			return txErr
		}
		artifacts, txErr := c.content.ListModuleArtifacts(ctx, module.ID)
		if txErr != nil {
			return txErr
		}
		var published *entities.ModuleCommit
		hasChanges := len(draft.Documents)+len(draft.Folders)+len(draft.Resources) > 0
		if publishedID != nil {
			commit, commitErr := c.content.GetModuleCommit(ctx, module.ID, *publishedID, false)
			if commitErr != nil {
				return commitErr
			}
			published = &commit
			hasChanges = contentHash(draft) != commit.ContentHash
		}
		result = entities.ModuleDraftState{
			Module: module, Archived: module.DeletedAt != nil, DraftSequence: sequence,
			PublishedCommit: published, HasUnpublishedChanges: hasChanges,
			Folders: draft.Folders, Documents: draft.Documents, Resources: draft.Resources, Artifacts: artifacts,
		}
		return nil
	})
	return result, contentError(err)
}

func (c *Content) draftSnapshot(ctx context.Context, moduleID string, delivered map[string]bool) (entities.ModuleCommitSnapshot, error) {
	folders, err := c.content.ListModuleFolders(ctx, moduleID, false)
	if err != nil {
		return entities.ModuleCommitSnapshot{}, err
	}
	docs, err := c.content.ListModuleDocuments(ctx, moduleID, false)
	if err != nil {
		return entities.ModuleCommitSnapshot{}, err
	}
	resources, err := c.content.ListModuleResources(ctx, moduleID, false)
	if err != nil {
		return entities.ModuleCommitSnapshot{}, err
	}
	for index := range docs {
		value := delivered == nil || docs[index].Exported || delivered[docs[index].Type+":"+docs[index].Identity]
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

// mutateDraft runs fn under the module lock with the draft revision guard and advances the draft sequence.
func (c *Content) mutateDraft(ctx context.Context, moduleID string, expectedDraft *int64, fn func(context.Context, int64) error) (int64, error) {
	var sequence int64
	err := c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		current, _, err := c.content.LockModule(ctx, moduleID)
		if err != nil {
			return err
		}
		if expectedDraft != nil && *expectedDraft != current {
			return ports.ErrModuleConflict
		}
		if sequence, err = c.content.BumpModuleDraft(ctx, moduleID, &current); err != nil {
			return err
		}
		return fn(ctx, sequence)
	})
	return sequence, contentError(err)
}

func (c *Content) recordDocument(ctx context.Context, moduleID string, document entities.ModuleDocument, sequence int64, operation string, origin *string, actor string) error {
	raw, _ := json.Marshal(document)
	sum := sha256.Sum256(raw)
	return c.content.InsertModuleDocumentRevision(ctx, moduleID, document, sequence, operation, origin, raw, hex.EncodeToString(sum[:]), actor)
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
	_, err = c.mutateDraft(ctx, module.ID, nil, func(ctx context.Context, sequence int64) error {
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
	_, err = c.mutateDraft(ctx, module.ID, nil, func(ctx context.Context, sequence int64) error {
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

// DocumentHistory lists draft revisions of a module document, including carried-over workspace history.
func (c *Content) DocumentHistory(ctx context.Context, identity, kind, documentIdentity string) ([]entities.ModuleDocumentRevision, error) {
	if _, err := requirePublisher(ctx); err != nil {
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
	return c.content.ListModuleDocumentRevisions(ctx, module.ID, kind, document.ID, 200)
}

// SaveFolder creates (expected=0) or updates a module folder. Moving or renaming a
// folder never changes document references: they use module:entity identities.
func (c *Content) SaveFolder(ctx context.Context, identity string, value entities.ModuleFolder, expected int, deleted bool) (entities.ModuleFolder, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return value, err
	}
	value.Identity, value.DisplayName = strings.TrimSpace(value.Identity), strings.TrimSpace(value.DisplayName)
	if value.Identity == "" || len(value.Identity) > 160 || strings.Contains(value.Identity, ":") || value.DisplayName == "" || utf8.RuneCountInString(value.DisplayName) > 160 {
		return value, domainerrors.InvalidInput("module_folder_invalid", "Folder identity and displayName are required")
	}
	var result entities.ModuleFolder
	_, err = c.mutateDraft(ctx, module.ID, nil, func(ctx context.Context, _ int64) error {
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
			if deleted {
				now := time.Now().UTC()
				value.DeletedAt = &now
				oldParent, resolveErr := c.content.ResolveModuleFolder(ctx, module.ID, existing.ParentIdentity)
				if resolveErr != nil {
					return resolveErr
				}
				if moveErr := c.content.MoveModuleFolderChildren(ctx, module.ID, existing.ID, oldParent, actor); moveErr != nil {
					return moveErr
				}
				parentID = oldParent
			}
		}
		result, txErr = c.content.UpsertModuleFolder(ctx, module.ID, value, parentID, expected)
		return txErr
	})
	return result, err
}

// SaveResource creates (expected=0) or updates an exported runtime resource.
func (c *Content) SaveResource(ctx context.Context, identity string, value entities.ModuleResource, expected int, deleted bool) (entities.ModuleResource, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return value, err
	}
	if !deleted {
		if err = validateResource(&value); err != nil {
			return value, err
		}
	}
	var result entities.ModuleResource
	_, err = c.mutateDraft(ctx, module.ID, nil, func(ctx context.Context, _ int64) error {
		if expected > 0 {
			existing, getErr := c.content.GetModuleResource(ctx, module.ID, value.ID)
			if getErr != nil {
				return getErr
			}
			if existing.Revision != expected {
				return ports.ErrModuleConflict
			}
			if deleted {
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
		result, txErr = c.content.SaveModuleResource(ctx, module.ID, value, expected, actor)
		return txErr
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

// Publish creates a new current commit from the draft. A repeated publish without
// changes is idempotent and returns the current commit with created=false.
func (c *Content) Publish(ctx context.Context, identity string, expectedDraft int64, message string, delivered []string) (entities.ModuleCommit, bool, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleCommit{}, false, err
	}
	message = strings.TrimSpace(message)
	if message == "" || utf8.RuneCountInString(message) > 2000 {
		return entities.ModuleCommit{}, false, domainerrors.InvalidInput("module_commit_message_invalid", "Commit message is required")
	}
	var deliveredSet map[string]bool
	if delivered != nil {
		deliveredSet = map[string]bool{}
		for _, item := range delivered {
			deliveredSet[item] = true
		}
	}
	var result entities.ModuleCommit
	created := false
	err = c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		current, publishedID, txErr := c.content.LockModule(ctx, module.ID)
		if txErr != nil {
			return txErr
		}
		if current != expectedDraft {
			return ports.ErrModuleConflict
		}
		snapshot, txErr := c.draftSnapshot(ctx, module.ID, deliveredSet)
		if txErr != nil {
			return txErr
		}
		hash := contentHash(snapshot)
		if publishedID != nil {
			existing, getErr := c.content.GetModuleCommit(ctx, module.ID, *publishedID, false)
			if getErr != nil {
				return getErr
			}
			if existing.ContentHash == hash {
				result = existing
				return nil
			}
		}
		result, txErr = c.content.InsertModuleCommit(ctx, module.ID, entities.ModuleCommit{
			ID: uuid.NewString(), ParentCommitID: publishedID, DraftSequence: current, Message: message,
			Operation: "publish", ContentHash: hash, CreatedBy: entities.Actor{ID: actor},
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
	if _, err := requirePublisher(ctx); err != nil {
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

// RestoreCommit publishes the content of an older commit as a new current commit
// and resets the draft to it. Subscribers never get rolled back implicitly.
func (c *Content) RestoreCommit(ctx context.Context, identity, commitID string, expectedDraft int64) (entities.ModuleCommit, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleCommit{}, err
	}
	var result entities.ModuleCommit
	err = c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		current, publishedID, txErr := c.content.LockModule(ctx, module.ID)
		if txErr != nil {
			return txErr
		}
		if current != expectedDraft {
			return ports.ErrModuleConflict
		}
		source, txErr := c.content.GetModuleCommit(ctx, module.ID, commitID, true)
		if txErr != nil {
			return txErr
		}
		if txErr = c.content.ReplaceModuleDraft(ctx, module.ID, actor, *source.Snapshot); txErr != nil {
			return txErr
		}
		sequence, txErr := c.content.BumpModuleDraft(ctx, module.ID, &current)
		if txErr != nil {
			return txErr
		}
		restored := *source.Snapshot
		for index := range restored.Documents {
			document, getErr := c.content.GetModuleDocument(ctx, module.ID, restored.Documents[index].Type, restored.Documents[index].Identity)
			if getErr != nil {
				return getErr
			}
			document.ModuleIdentity = module.Identity
			if recordErr := c.recordDocument(ctx, module.ID, document, sequence, "restore", nil, actor); recordErr != nil {
				return recordErr
			}
		}
		result, txErr = c.content.InsertModuleCommit(ctx, module.ID, entities.ModuleCommit{
			ID: uuid.NewString(), ParentCommitID: publishedID, DraftSequence: sequence,
			Message: "Restore commit " + strings.TrimSpace(strconvSequence(source.Sequence)), Operation: "restore",
			RestoredFromID: &source.ID, ContentHash: source.ContentHash, CreatedBy: entities.Actor{ID: actor},
		}, restored)
		return txErr
	})
	return result, contentError(err)
}

func strconvSequence(value int64) string {
	raw, _ := json.Marshal(value)
	return "#" + string(raw)
}

// Exports summarizes public entry points of a published snapshot.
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

// Catalog lists catalog cards with public export summaries. Sources and drafts are never included.
func (c *Content) Catalog(ctx context.Context, deleted bool) ([]entities.ModuleCatalogItem, error) {
	if deleted {
		if _, err := requirePublisher(ctx); err != nil {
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
	_, publishedID, err := c.content.LockModuleRead(ctx, value.ID)
	if err != nil || publishedID == nil {
		return item, err
	}
	commit, err := c.content.GetModuleCommit(ctx, value.ID, *publishedID, true)
	if err != nil {
		return item, err
	}
	item.PublishedCommit = &entities.ModuleCommitRef{ID: commit.ID, Sequence: commit.Sequence, CreatedAt: commit.CreatedAt}
	item.Exports = Exports(value.Identity, *commit.Snapshot)
	return item, nil
}

// CatalogItem returns one catalog card.
func (c *Content) CatalogItem(ctx context.Context, identity string) (entities.ModuleCatalogItem, error) {
	if _, err := shared.Actor(ctx); err != nil {
		return entities.ModuleCatalogItem{}, err
	}
	value, err := c.catalog.GetModule(ctx, identity)
	if err == nil && value.DeletedAt != nil {
		if _, adminErr := requirePublisher(ctx); adminErr != nil {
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
