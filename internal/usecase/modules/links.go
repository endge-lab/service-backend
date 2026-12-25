package modules

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
)

// Links lists module subscriptions of the current workspace.
func (c *Content) Links(ctx context.Context) ([]entities.ModuleLink, error) {
	if _, err := shared.Actor(ctx); err != nil {
		return nil, err
	}
	scope, err := shared.Access(ctx)
	if err != nil {
		return nil, err
	}
	return c.content.ListWorkspaceModuleLinks(ctx, scope.Workspace.ID)
}

// SetLink connects or disconnects a module for the current workspace only. It is
// idempotent and guarded by the workspace revision. Connecting an archived module
// is rejected; disconnecting it stays possible. The backend does not traverse the
// reference graph here: Configurator blocks disconnecting used modules and the
// compiler reports references that remain after a direct API change.
func (c *Content) SetLink(ctx context.Context, identity string, connected bool, expectedRevision int) (*entities.Workspace, bool, error) {
	current, scope, err := linkAccess(ctx, connected)
	if err != nil {
		return nil, false, err
	}
	if expectedRevision <= 0 {
		return nil, false, shared.PreconditionRequired()
	}
	module, err := c.catalog.GetModule(ctx, identity)
	if err != nil {
		return nil, false, contentError(err)
	}
	var workspace *entities.Workspace
	changed := false
	err = c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if connected && module.DeletedAt == nil {
			if _, _, lockErr := c.content.LockModule(ctx, module.ID, module.Identity); lockErr != nil {
				return lockErr
			}
		}
		linked, txErr := c.content.WorkspaceLinkedToModule(ctx, scope.Workspace.ID, module.ID)
		if txErr != nil {
			return txErr
		}
		if linked == connected {
			return nil
		}
		if connected && module.DeletedAt != nil {
			return domainerrors.Conflict("module_archived", "Archived modules cannot be connected")
		}
		if workspace, txErr = c.content.TouchWorkspaceRevision(ctx, scope.Workspace.ID, current.User.ID, expectedRevision); txErr != nil {
			return txErr
		}
		if changed, txErr = c.content.SetWorkspaceModuleLink(ctx, scope.Workspace.ID, module.ID, current.User.ID, connected); txErr != nil {
			return txErr
		}
		return c.history.RecordWorkspace(ctx, *workspace, "update")
	})
	if err != nil {
		if err == ports.ErrModuleConflict {
			return nil, false, shared.RevisionConflict()
		}
		return nil, false, contentError(err)
	}
	return workspace, changed, nil
}

// LiveViews returns subscribed modules for /domain: the live state with
// delivered documents only (exports and what they reference). Unreachable
// internal documents, history and authors never reach consumers. The last commit
// is informational. assetPath builds the workspace-scoped asset address.
func (c *Content) LiveViews(ctx context.Context, workspaceID string, assetPath func(module, artifact, file string) string) ([]entities.ModuleLiveView, error) {
	links, err := c.content.ListWorkspaceModuleLinks(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	result := make([]entities.ModuleLiveView, 0, len(links))
	for _, link := range links {
		module, getErr := c.catalog.GetModule(ctx, link.ModuleIdentity)
		if getErr != nil {
			return nil, getErr
		}
		view := entities.ModuleLiveView{
			Identity: module.Identity, Name: module.Name, Description: module.Description, Archived: module.DeletedAt != nil,
			Folders: []entities.ModuleFolder{}, Documents: map[string][]map[string]any{}, Resources: []entities.ModuleLiveResource{},
		}
		_, headID, readErr := c.content.LockModuleRead(ctx, module.ID)
		if readErr != nil {
			return nil, readErr
		}
		if headID != nil {
			commit, commitErr := c.content.GetModuleCommit(ctx, module.ID, *headID, false)
			if commitErr != nil {
				return nil, commitErr
			}
			view.Commit = &entities.ModuleCommitRef{ID: commit.ID, Sequence: commit.Sequence, CreatedAt: commit.CreatedAt}
		}
		current, snapshotErr := c.currentSnapshot(ctx, module)
		if snapshotErr != nil {
			return nil, snapshotErr
		}
		view.Folders = publishedFolders(&current)
		for _, document := range current.Documents {
			if document.Delivered == nil || !*document.Delivered {
				continue
			}
			view.Documents[document.Type] = append(view.Documents[document.Type], publishedDocument(document))
		}
		artifacts := map[string]entities.ModuleArtifact{}
		for _, resource := range current.Resources {
			item := entities.ModuleLiveResource{ModuleResource: resource, Reference: module.Identity + ":" + resource.ID}
			item.UpdatedBy, item.Revision = entities.Actor{}, 0
			if resource.ArtifactID != nil {
				artifact, ok := artifacts[*resource.ArtifactID]
				if !ok {
					if artifact, err = c.content.GetModuleArtifact(ctx, module.ID, *resource.ArtifactID, false); err != nil {
						return nil, err
					}
					artifacts[artifact.ID] = artifact
				}
				item.Artifact = &entities.ModuleLiveArtifact{ID: artifact.ID, SHA256: artifact.SHA256, HasCSS: artifact.HasCSS, JS: assetPath(module.Identity, artifact.ID, "module.js")}
				if artifact.HasCSS {
					item.Artifact.CSS = assetPath(module.Identity, artifact.ID, "module.css")
				}
			}
			view.Resources = append(view.Resources, item)
		}
		result = append(result, view)
	}
	return result, nil
}

func publishedFolders(snapshot *entities.ModuleCommitSnapshot) []entities.ModuleFolder {
	result := make([]entities.ModuleFolder, 0, len(snapshot.Folders))
	for _, folder := range snapshot.Folders {
		folder.UpdatedBy, folder.Revision = entities.Actor{}, 0
		result = append(result, folder)
	}
	return result
}

// publishedDocument uses the same item shape as workspace documents in /domain.
// Author identities are not exposed to other workspaces.
func publishedDocument(document entities.ModuleDocument) map[string]any {
	item := map[string]any{}
	_ = json.Unmarshal(document.Data, &item)
	item["identity"] = document.Identity
	item["displayName"] = document.DisplayName
	item["description"] = document.Description
	item["folderIdentity"] = document.FolderIdentity
	item["managedBy"] = "user"
	item["meta"] = canonical(document.Meta)
	item["active"] = true
	item["exported"] = document.Exported
	item["state"] = map[string]any{"id": document.ID, "revision": document.Revision}
	return item
}

// LinkIdentities returns subscribed module identities sorted for snapshots and commits.
func (c *Content) LinkIdentities(ctx context.Context, workspaceID string) ([]string, error) {
	links, err := c.content.ListWorkspaceModuleLinks(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(links))
	for _, link := range links {
		result = append(result, link.ModuleIdentity)
	}
	sort.Strings(result)
	return result, nil
}

// LiveModules implements the workspace_state live module source.
func (c *Content) LiveModules(ctx context.Context, workspaceID string) ([]entities.ModuleLiveView, error) {
	return c.LiveViews(ctx, workspaceID, func(module, artifact, file string) string {
		return c.assetBase + "/api/v1/workspace-modules/" + module + "/artifacts/" + artifact + "/assets/" + file
	})
}

// RestoreCommitLinks replaces the workspace links with the set captured by a workspace commit.
func (c *Content) RestoreCommitLinks(ctx context.Context, workspaceID, commitID, actorID string) error {
	identities, err := c.content.CommitModuleLinks(ctx, workspaceID, commitID)
	if err != nil {
		return err
	}
	_, err = c.content.ReplaceWorkspaceModuleLinks(ctx, workspaceID, identities, actorID)
	return err
}

// SetAssetBase sets the HTTP base path used in subscriber asset addresses.
func (c *Content) SetAssetBase(base string) { c.assetBase = base }
