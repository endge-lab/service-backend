package ports

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/endge-lab/service-backend/internal/domain/entities"
)

var ErrModuleConflict = errors.New("module identity, revision or version conflict")

type ModuleRepository interface {
	ListModules(context.Context, bool) ([]entities.Module, error)
	GetModule(context.Context, string) (entities.Module, error)
	CreateOrRestoreModule(context.Context, entities.Module) (entities.Module, error)
	ModuleRenameBlocker(ctx context.Context, module entities.Module, previous string) (string, error)
	PatchModule(context.Context, string, entities.Module) (entities.Module, error)
	SetModuleDeleted(context.Context, string, int64, string, bool) (entities.Module, error)
	ListModuleVersions(context.Context, string) ([]entities.ModuleVersion, error)
	GetModuleVersion(context.Context, string, string, bool) (entities.ModuleVersion, error)
	PublishModuleVersion(context.Context, string, entities.ModuleVersion) (entities.ModuleVersion, error)
}

// ModuleContentRepository stores module-owned folders, documents, resources,
// artifacts, commits and workspace links.
type ModuleContentRepository interface {
	LockModule(context.Context, string, string) (int64, *string, error)
	LockModuleRead(context.Context, string) (int64, *string, error)
	BumpModuleSequence(context.Context, string, *int64) (int64, error)
	ListModuleFolders(context.Context, string, bool) ([]entities.ModuleFolder, error)
	GetModuleFolder(context.Context, string, string) (entities.ModuleFolder, error)
	ResolveModuleFolder(context.Context, string, *string) (*string, error)
	ModuleFolderWouldCycle(context.Context, string, string, string) (bool, error)
	UpsertModuleFolder(context.Context, string, entities.ModuleFolder, *string, int) (entities.ModuleFolder, error)
	MoveModuleFolderChildren(context.Context, string, string, *string, string) error
	ListModuleDocuments(context.Context, string, bool) ([]entities.ModuleDocument, error)
	GetModuleDocument(context.Context, string, string, string) (entities.ModuleDocument, error)
	InsertModuleDocument(context.Context, string, entities.ModuleDocument, *string) (entities.ModuleDocument, error)
	UpdateModuleDocument(context.Context, string, entities.ModuleDocument, int, *string) (entities.ModuleDocument, error)
	ReplaceModuleState(context.Context, string, string, entities.ModuleCommitSnapshot) error
	ListModuleResources(context.Context, string, bool) ([]entities.ModuleResource, error)
	GetModuleResource(context.Context, string, string) (entities.ModuleResource, error)
	SaveModuleResource(context.Context, string, entities.ModuleResource, int, string) (entities.ModuleResource, error)
	InsertModuleRevision(context.Context, string, entities.ModuleRevision) error
	CopyWorkspaceDocumentHistory(context.Context, string, string, string, string, int64) error
	ListModuleRevisions(context.Context, string, entities.ModuleRevisionFilter) ([]entities.ModuleRevision, int, error)
	GetModuleRevision(context.Context, string, string) (entities.ModuleRevision, error)
	SaveModuleArtifact(context.Context, string, entities.ModuleArtifact) (entities.ModuleArtifact, bool, error)
	GetModuleArtifact(context.Context, string, string, bool) (entities.ModuleArtifact, error)
	ListModuleArtifacts(context.Context, string) ([]entities.ModuleArtifact, error)
	ModuleArtifactInUse(context.Context, string, string) (bool, error)
	InsertModuleCommit(context.Context, string, entities.ModuleCommit, entities.ModuleCommitSnapshot) (entities.ModuleCommit, error)
	GetModuleCommit(context.Context, string, string, bool) (entities.ModuleCommit, error)
	ListModuleCommits(context.Context, string, int, int) ([]entities.ModuleCommit, int, error)
	ModuleCommitSnapshot(context.Context, string) (entities.ModuleCommitSnapshot, error)
	ListWorkspaceModuleLinks(context.Context, string) ([]entities.ModuleLink, error)
	SetWorkspaceModuleLink(context.Context, string, string, string, bool) (bool, error)
	ReplaceWorkspaceModuleLinks(context.Context, string, []string, string) ([]string, error)
	ModuleLinkedWorkspaceIDs(context.Context, string) (map[string]bool, error)
	WorkspaceLinkedToModule(context.Context, string, string) (bool, error)
	TouchWorkspaceRevision(context.Context, string, string, int) (*entities.Workspace, error)
	GetModuleTransfer(context.Context, string) (json.RawMessage, string, error)
	InsertModuleTransfer(context.Context, string, string, string, string, string, json.RawMessage) error
	ListUsageWorkspaces(context.Context, string, bool) ([]entities.Workspace, error)
	GetWorkspaceRecord(context.Context, string) (*entities.Workspace, error)
	CommitModuleLinks(context.Context, string, string) ([]string, error)
}
