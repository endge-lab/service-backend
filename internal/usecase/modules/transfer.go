package modules

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/documents"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
	"github.com/google/uuid"
)

// TransferDocument is a workspace document whose owner becomes the module.
type TransferDocument struct {
	Type     string `json:"type"`
	Identity string `json:"identity"`
	Revision int    `json:"revision"`
	Exported bool   `json:"exported"`
}

// TransferRewrite replaces the Source of a dependent workspace document. The new
// Source is produced by Configurator from the Core reference graph (AST ranges);
// the backend applies it atomically with the move and never searches strings.
type TransferRewrite struct {
	Type     string `json:"type"`
	Identity string `json:"identity"`
	Revision int    `json:"revision"`
	Source   string `json:"source"`
}

// TransferRequest is the confirmed plan of "Move to module".
type TransferRequest struct {
	RequestID        string             `json:"requestId"`
	ExpectedSequence int64              `json:"expectedChangeSequence"`
	TargetFolder     *string            `json:"targetFolder,omitempty"`
	Message          string             `json:"message"`
	Documents        []TransferDocument `json:"documents"`
	Rewrites         []TransferRewrite  `json:"rewrites"`
}

// TransferResult is stored for idempotent retries.
type TransferResult struct {
	Commit    entities.ModuleCommit `json:"commit"`
	Moved     []string              `json:"moved"`
	Rewritten []string              `json:"rewritten"`
	Connected bool                  `json:"connected"`
	DryRun    bool                  `json:"dryRun"`
}

var errTransferDryRun = errors.New("transfer dry run")

// Transfer moves workspace documents into a module in one transaction: module
// documents keep their id and history, dependent workspace documents switch to
// qualified references, the workspace gets linked, and a new module commit makes
// the documents available. Conflicts or failures roll everything back, so the
// original never disappears without the moved copy. dryRun validates the same
// path and rolls back.
func (c *Content) Transfer(ctx context.Context, identity string, request TransferRequest, dryRun bool) (TransferResult, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return TransferResult{}, err
	}
	if err = requireFlags(ctx, true, true); err != nil {
		return TransferResult{}, err
	}
	_, scope, err := shared.WriteContext(ctx)
	if err != nil {
		return TransferResult{}, err
	}
	if _, err = uuid.Parse(request.RequestID); err != nil && !dryRun {
		return TransferResult{}, domainerrors.InvalidInput("module_transfer_request_invalid", "requestId must be a UUID")
	}
	if len(request.Documents) == 0 || len(request.Documents) > 200 || len(request.Rewrites) > 500 {
		return TransferResult{}, domainerrors.InvalidInput("module_transfer_request_invalid", "Select 1..200 documents and at most 500 rewrites")
	}
	if !dryRun {
		if stored, owner, getErr := c.content.GetModuleTransfer(ctx, request.RequestID); getErr == nil {
			if owner != actor {
				return TransferResult{}, domainerrors.Conflict("module_transfer_request_reused", "requestId was used by another actor")
			}
			var result TransferResult
			_ = json.Unmarshal(stored, &result)
			return result, nil
		} else if !errors.Is(getErr, ports.ErrNotFound) {
			return TransferResult{}, getErr
		}
	}
	var result TransferResult
	err = c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		current, headID, txErr := c.content.LockModule(ctx, module.ID, module.Identity)
		if txErr != nil {
			return txErr
		}
		if current != request.ExpectedSequence {
			return ports.ErrModuleConflict
		}
		folderID, txErr := c.content.ResolveModuleFolder(ctx, module.ID, request.TargetFolder)
		if txErr != nil {
			return domainerrors.InvalidInput("module_folder_parent_invalid", "Target folder must be an active folder of the module")
		}
		sequence, txErr := c.content.BumpModuleSequence(ctx, module.ID, &current)
		if txErr != nil {
			return txErr
		}
		txctx, txErr := c.history.BeginBatch(ctx, &scope.Workspace.ID, "update", actor)
		if txErr != nil {
			return txErr
		}
		moved := map[string]bool{}
		for _, item := range request.Documents {
			if !slices.Contains(entities.ModuleDocumentCollections, item.Type) {
				return domainerrors.WithDetails(domainerrors.InvalidInput("module_collection_unsupported", "This document kind stays in the workspace"), map[string]any{"type": item.Type, "identity": item.Identity})
			}
			original, getErr := c.documents.GetDocument(txctx, scope.Workspace.ID, item.Type, item.Identity, false)
			if getErr != nil {
				return domainerrors.WithDetails(domainerrors.NotFound("module_transfer_source_missing", "Workspace document is missing"), map[string]any{"type": item.Type, "identity": item.Identity})
			}
			if original.Revision != item.Revision {
				return domainerrors.WithDetails(shared.RevisionConflict(), map[string]any{"type": item.Type, "identity": item.Identity})
			}
			if _, conflictErr := c.content.GetModuleDocument(txctx, module.ID, item.Type, item.Identity); conflictErr == nil {
				return domainerrors.WithDetails(domainerrors.Conflict("module_transfer_name_conflict", "The module already has a document with this identity"), map[string]any{"type": item.Type, "identity": item.Identity})
			}
			if _, validateErr := documents.ModuleDocumentInput(item.Type, documents.DocumentInputMap(*original), actor); validateErr != nil {
				return validateErr
			}
			value := entities.ModuleDocument{Document: *original, ModuleIdentity: module.Identity, Exported: item.Exported}
			value.WorkspaceID, value.WorkspaceFolderIdentity, value.Revision = "", nil, 1
			value.UpdatedBy = entities.Actor{ID: actor}
			if folderID == nil {
				value.FolderIdentity = nil
			} else {
				value.FolderIdentity = request.TargetFolder
			}
			saved, insertErr := c.content.InsertModuleDocument(txctx, module.ID, value, folderID)
			if insertErr != nil {
				return insertErr
			}
			saved.ModuleIdentity = module.Identity
			if historyErr := c.content.CopyWorkspaceDocumentHistory(txctx, module.ID, scope.Workspace.ID, item.Type, original.ID, sequence); historyErr != nil {
				return historyErr
			}
			if recordErr := c.recordDocument(txctx, module.ID, saved, sequence, "transfer", &scope.Workspace.ID, actor); recordErr != nil {
				return recordErr
			}
			now := time.Now().UTC()
			tombstone := *original
			tombstone.DeletedAt, tombstone.Active, tombstone.UpdatedBy = &now, false, entities.Actor{ID: actor}
			workspaceFolderID, resolveErr := c.resolveWorkspaceFolder(txctx, scope.Workspace.ID, *original)
			if resolveErr != nil {
				return resolveErr
			}
			deleted, updateErr := c.documents.UpdateDocument(txctx, tombstone, original.Revision, workspaceFolderID)
			if updateErr != nil {
				return updateErr
			}
			if _, recordErr := c.history.RecordDocument(txctx, *deleted, "delete", nil); recordErr != nil {
				return recordErr
			}
			moved[item.Type+":"+item.Identity] = true
			result.Moved = append(result.Moved, module.Identity+":"+item.Identity)
		}
		for _, rewrite := range request.Rewrites {
			if _, viaToken := entities.AccessTokenFromContext(txctx); viaToken && rewrite.Type == entities.CollectionAuthProfiles {
				return domainerrors.Forbidden("access_token_admin_forbidden", "Access tokens cannot rewrite authentication profiles")
			}
			if moved[rewrite.Type+":"+rewrite.Identity] {
				continue
			}
			existing, getErr := c.documents.GetDocument(txctx, scope.Workspace.ID, rewrite.Type, rewrite.Identity, false)
			if getErr != nil {
				return domainerrors.WithDetails(domainerrors.NotFound("module_transfer_rewrite_missing", "Dependent workspace document is missing"), map[string]any{"type": rewrite.Type, "identity": rewrite.Identity})
			}
			if existing.Revision != rewrite.Revision {
				return domainerrors.WithDetails(shared.RevisionConflict(), map[string]any{"type": rewrite.Type, "identity": rewrite.Identity})
			}
			next, changed, patchErr := documents.ModuleDocumentPatch(*existing, map[string]any{"source": rewrite.Source}, actor)
			if patchErr != nil {
				return patchErr
			}
			if !changed {
				continue
			}
			workspaceFolderID, resolveErr := c.resolveWorkspaceFolder(txctx, scope.Workspace.ID, next)
			if resolveErr != nil {
				return resolveErr
			}
			updated, updateErr := c.documents.UpdateDocument(txctx, next, existing.Revision, workspaceFolderID)
			if updateErr != nil {
				return updateErr
			}
			if _, recordErr := c.history.RecordDocument(txctx, *updated, "update", nil); recordErr != nil {
				return recordErr
			}
			result.Rewritten = append(result.Rewritten, rewrite.Type+":"+rewrite.Identity)
		}
		linked, txErr := c.content.WorkspaceLinkedToModule(txctx, scope.Workspace.ID, module.ID)
		if txErr != nil {
			return txErr
		}
		if !linked {
			workspace, touchErr := c.content.TouchWorkspaceRevision(txctx, scope.Workspace.ID, actor, 0)
			if touchErr != nil {
				return touchErr
			}
			if _, txErr = c.content.SetWorkspaceModuleLink(txctx, scope.Workspace.ID, module.ID, actor, true); txErr != nil {
				return txErr
			}
			if txErr = c.history.RecordWorkspace(txctx, *workspace, "update"); txErr != nil {
				return txErr
			}
			result.Connected = true
		}
		message := strings.TrimSpace(request.Message)
		if message == "" {
			message = "Move documents from workspace " + scope.Workspace.Identity
		}
		// The moved documents are live in the module at once; the transfer commit marks the point.
		snapshot, txErr := c.currentSnapshot(txctx, module)
		if txErr != nil {
			return txErr
		}
		result.Commit, txErr = c.content.InsertModuleCommit(txctx, module.ID, entities.ModuleCommit{
			ID: uuid.NewString(), ParentCommitID: headID, ChangeSequence: sequence, Message: message,
			Operation: "transfer", ContentHash: contentHash(snapshot), CreatedBy: entities.Actor{ID: actor},
		}, snapshot)
		if txErr != nil {
			return txErr
		}
		if dryRun {
			result.DryRun = true
			return errTransferDryRun
		}
		raw, _ := json.Marshal(result)
		return c.content.InsertModuleTransfer(txctx, request.RequestID, module.ID, scope.Workspace.ID, result.Commit.ID, actor, raw)
	})
	if errors.Is(err, errTransferDryRun) {
		return result, nil
	}
	if err != nil {
		return TransferResult{}, contentError(err)
	}
	return result, nil
}

func (c *Content) resolveWorkspaceFolder(ctx context.Context, workspaceID string, document entities.Document) (*string, error) {
	if document.FolderIdentity == nil {
		return nil, nil
	}
	return c.documents.ResolveFolder(ctx, workspaceID, *document.FolderIdentity, entities.FolderEntityType(document.Type))
}
