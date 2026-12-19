package documents

import (
	"encoding/json"
	"slices"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
)

// ModuleDocumentInput validates a module-owned document with the same contract as
// workspace documents and returns the shared DTO. Workspace-only placement fields
// are rejected because module documents live in the module folder tree.
func ModuleDocumentInput(kind string, input map[string]any, actorID string) (entities.Document, error) {
	if !slices.Contains(entities.ModuleDocumentCollections, kind) {
		return entities.Document{}, domainerrors.WithDetails(domainerrors.InvalidInput("module_collection_unsupported", "This document kind cannot be owned by a module"), map[string]any{"collection": kind})
	}
	if err := rejectReadOnly(input); err != nil {
		return entities.Document{}, err
	}
	if _, ok := input["workspaceFolderIdentity"]; ok {
		return entities.Document{}, domainerrors.InvalidInput("module_workspace_placement_unsupported", "Module documents use module folders")
	}
	normalizeFolderInput(kind, input)
	if err := validateDocument(kind, input); err != nil {
		return entities.Document{}, err
	}
	return documentFromInput(kind, "", input, actorID), nil
}

// ModuleDocumentPatch applies a partial update with the workspace document contract.
func ModuleDocumentPatch(existing entities.Document, patch map[string]any, actorID string) (entities.Document, bool, error) {
	if err := rejectReadOnly(patch); err != nil {
		return existing, false, err
	}
	if _, ok := patch["workspaceFolderIdentity"]; ok {
		return existing, false, domainerrors.InvalidInput("module_workspace_placement_unsupported", "Module documents use module folders")
	}
	normalizeFolderInput(existing.Type, patch)
	next := applyPatch(existing, patch, actorID)
	if err := validateDocument(existing.Type, documentAsInput(next)); err != nil {
		return existing, false, err
	}
	return next, checksumContent(existing) != checksumContent(next), nil
}

// DocumentContentChecksum exposes the no-op comparison used by document history.
func DocumentContentChecksum(document entities.Document) string { return checksumContent(document) }

// DocumentInputMap converts a stored document back to the transport shape.
func DocumentInputMap(document entities.Document) map[string]any {
	result := map[string]any{}
	_ = json.Unmarshal(document.Data, &result)
	result["identity"], result["displayName"] = document.Identity, document.DisplayName
	if document.Description != nil {
		result["description"] = *document.Description
	}
	if document.FolderIdentity != nil {
		result["folderIdentity"] = *document.FolderIdentity
	}
	return result
}
