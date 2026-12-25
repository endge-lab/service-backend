package entities

import (
	"encoding/json"
	"time"
)

// ModuleDocumentCollections are the reusable document kinds a shared module may own.
// Workspace-bound kinds (auth profiles, vocabs with credentials, configurations,
// facets, navigations, simulations, actions, streams) keep their workspace semantics.
var ModuleDocumentCollections = []string{
	CollectionTypes,
	CollectionQueries,
	CollectionStores,
	CollectionUpdates,
	CollectionCompositions,
	CollectionComponents,
	CollectionComputations,
	CollectionConverters,
	CollectionFilters,
	CollectionStyles,
	CollectionI18nBundles,
	CollectionMocks,
	CollectionDataViews,
}

const (
	ModuleResourceRenderer       = "renderer"
	ModuleResourceTimelinePreset = "timeline-preset"
	ModuleContractTimelinePreset = "timeline-preset"
	ModuleContractRendererPrefix = "sfc-renderer:"
)

// ModuleFolder is one node of the module-owned folder tree. The module row is the
// visible root; a nil ParentIdentity places the folder directly under the module.
type ModuleFolder struct {
	ID             string          `json:"id"`
	Identity       string          `json:"identity"`
	DisplayName    string          `json:"displayName"`
	Description    *string         `json:"description,omitempty"`
	ParentIdentity *string         `json:"parentIdentity,omitempty"`
	Meta           json.RawMessage `json:"meta" swaggertype:"object"`
	Revision       int             `json:"revision"`
	DeletedAt      *time.Time      `json:"deletedAt,omitempty"`
	UpdatedBy      Actor           `json:"updatedBy"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

// ModuleDocument wraps the shared document DTO with module-only flags.
type ModuleDocument struct {
	Document
	ModuleIdentity string `json:"moduleIdentity"`
	Exported       bool   `json:"exported"`
	// Delivered marks documents of the runtime closure delivered to subscribers:
	// exports and the internal documents they reference.
	Delivered *bool `json:"delivered,omitempty"`
}

// ModuleResource is an explicitly exported runtime resource.
type ModuleResource struct {
	ID             string          `json:"id"`
	Kind           string          `json:"kind"`
	Contract       string          `json:"contract"`
	Label          string          `json:"label"`
	Description    *string         `json:"description,omitempty"`
	FolderIdentity *string         `json:"folderIdentity,omitempty"`
	ArtifactID     *string         `json:"artifactId,omitempty"`
	Entrypoint     *string         `json:"entrypoint,omitempty"`
	Definition     json.RawMessage `json:"definition,omitempty" swaggertype:"object"`
	Revision       int             `json:"revision"`
	DeletedAt      *time.Time      `json:"deletedAt,omitempty"`
	UpdatedBy      Actor           `json:"updatedBy"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

// ModuleArtifact is an immutable code artifact; identical bytes are stored once.
type ModuleArtifact struct {
	ID        string                 `json:"id"`
	SHA256    string                 `json:"sha256"`
	HasCSS    bool                   `json:"hasCss"`
	Size      int                    `json:"size"`
	Manifest  ModuleArtifactManifest `json:"manifest"`
	CreatedBy Actor                  `json:"createdBy"`
	CreatedAt time.Time              `json:"createdAt"`
	Archive   []byte                 `json:"-"`
}

// ModuleArtifactManifest is manifest format 3: version-less, with explicit exports.
type ModuleArtifactManifest struct {
	Identity      string                 `json:"identity"`
	FormatVersion int                    `json:"formatVersion"`
	HostAPI       int                    `json:"hostApi"`
	Exports       []ModuleArtifactExport `json:"exports"`
}

// ModuleArtifactExport declares one resource implemented by the artifact.
type ModuleArtifactExport struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Contract   string `json:"contract"`
	Entrypoint string `json:"entrypoint"`
	Label      string `json:"label,omitempty"`
}

// ModuleCommit is a named checkpoint in the module history with a full snapshot.
type ModuleCommit struct {
	AccessTokenID   *string               `json:"accessTokenId,omitempty"`
	AccessTokenName *string               `json:"accessTokenName,omitempty"`
	ID              string                `json:"id"`
	ParentCommitID  *string               `json:"parentCommitId,omitempty"`
	Sequence        int64                 `json:"sequence"`
	ChangeSequence  int64                 `json:"changeSequence"`
	Message         string                `json:"message"`
	Operation       string                `json:"operation"`
	RestoredFromID  *string               `json:"restoredFromId,omitempty"`
	ContentHash     string                `json:"contentHash"`
	CreatedBy       Actor                 `json:"createdBy"`
	CreatedAt       time.Time             `json:"createdAt"`
	Current         bool                  `json:"current"`
	Changes         []ModuleCommitChange  `json:"changes,omitempty"`
	Snapshot        *ModuleCommitSnapshot `json:"-"`
}

// ModuleCommitChange summarizes a difference between a commit and its parent.
type ModuleCommitChange struct {
	Kind      string `json:"kind"` // document | resource | folder
	Type      string `json:"type,omitempty"`
	Identity  string `json:"identity"`
	Operation string `json:"operation"` // create | update | delete
}

// ModuleCommitSnapshot is the complete immutable content of a commit.
type ModuleCommitSnapshot struct {
	Folders   []ModuleFolder   `json:"folders"`
	Documents []ModuleDocument `json:"documents"`
	Resources []ModuleResource `json:"resources"`
}

// ModuleCatalogItem is the catalog card visible to authenticated users. It never
// carries document sources or draft metadata.
type ModuleCatalogItem struct {
	Module
	Archived   bool                  `json:"archived"`
	LastCommit *ModuleCommitRef      `json:"lastCommit,omitempty"`
	Exports    []ModuleExportSummary `json:"exports"`
	Connected  *bool                 `json:"connected,omitempty"`
}

// ModuleCommitRef is the service identity of the last commit.
type ModuleCommitRef struct {
	ID        string    `json:"id"`
	Sequence  int64     `json:"sequence"`
	CreatedAt time.Time `json:"createdAt"`
}

// ModuleExportSummary is a public entry point of a module.
type ModuleExportSummary struct {
	Reference string `json:"reference"` // module-identity:entity-identity
	Kind      string `json:"kind"`      // document collection or resource kind
	Contract  string `json:"contract,omitempty"`
	Label     string `json:"label"`
}

// ModuleLink is a workspace subscription to a module.
type ModuleLink struct {
	ModuleIdentity string    `json:"moduleIdentity"`
	CreatedBy      Actor     `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
}

// ModuleLiveView is what a subscribed workspace receives in /domain.
type ModuleLiveView struct {
	Identity    string                      `json:"identity"`
	Name        string                      `json:"name"`
	Description string                      `json:"description"`
	Archived    bool                        `json:"archived"`
	Commit      *ModuleCommitRef            `json:"commit"`
	Folders     []ModuleFolder              `json:"folders"`
	Documents   map[string][]map[string]any `json:"documents"`
	Resources   []ModuleLiveResource        `json:"resources"`
}

// ModuleLiveResource adds delivery addresses to an exported resource.
type ModuleLiveResource struct {
	ModuleResource
	Reference string              `json:"reference"`
	Artifact  *ModuleLiveArtifact `json:"artifact,omitempty"`
}

// ModuleLiveArtifact addresses the immutable code of a resource.
type ModuleLiveArtifact struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	HasCSS bool   `json:"hasCss"`
	JS     string `json:"js"`
	CSS    string `json:"css,omitempty"`
}

// ModuleUsageWorkspace groups saved references of one visible workspace.
type ModuleUsageWorkspace struct {
	Workspace  string                 `json:"workspace"`
	Name       string                 `json:"displayName"`
	Connected  bool                   `json:"connected"`
	References []ModuleUsageReference `json:"references"`
}

// ModuleUsageReference is one saved reference to a module export.
type ModuleUsageReference struct {
	Source       string `json:"source"` // document | configuration
	DocumentType string `json:"documentType,omitempty"`
	Identity     string `json:"identity,omitempty"`
	DisplayName  string `json:"displayName,omitempty"`
	Path         string `json:"path,omitempty"`
	Target       string `json:"target"`
	Call         string `json:"call"`
	Conditional  bool   `json:"conditional,omitempty"`
}

// ModuleState is the live state of a module with internal documents, for platform admins.
type ModuleState struct {
	Module                Module           `json:"module"`
	Archived              bool             `json:"archived"`
	ChangeSequence        int64            `json:"changeSequence"`
	LastCommit            *ModuleCommit    `json:"lastCommit,omitempty"`
	HasUncommittedChanges bool             `json:"hasUncommittedChanges"`
	Folders               []ModuleFolder   `json:"folders"`
	Documents             []ModuleDocument `json:"documents"`
	Resources             []ModuleResource `json:"resources"`
	Artifacts             []ModuleArtifact `json:"artifacts"`
}

// ModuleRevision is one change in the module history: a document, folder or
// resource snapshot after a create, update, delete, restore or transfer.
type ModuleRevision struct {
	AccessTokenID   *string         `json:"accessTokenId,omitempty"`
	AccessTokenName *string         `json:"accessTokenName,omitempty"`
	ID              string          `json:"id"`
	ChangeSequence  int64           `json:"changeSequence"`
	Kind            string          `json:"kind" example:"document"`
	Type            string          `json:"type,omitempty" example:"types"`
	EntityID        string          `json:"entityId"`
	Identity        string          `json:"identity"`
	DisplayName     string          `json:"displayName"`
	Revision        int             `json:"revision"`
	Operation       string          `json:"operation" example:"update"`
	OriginWorkspace *string         `json:"originWorkspace,omitempty"`
	Committed       bool            `json:"committed"`
	CreatedAt       time.Time       `json:"createdAt"`
	CreatedBy       Actor           `json:"createdBy"`
	Snapshot        json.RawMessage `json:"snapshot,omitempty" swaggertype:"object"`
}

// ModuleRevisionFilter narrows the module history. Empty fields do not filter;
// AfterSequence/UpToSequence select the changes of one commit or the uncommitted tail.
type ModuleRevisionFilter struct {
	Kind          string
	Type          string
	EntityID      string
	AfterSequence int64
	UpToSequence  int64
	Limit         int
	Offset        int
}

// ModuleDiffEntry shows the before/after payload of one changed entry.
type ModuleDiffEntry struct {
	Kind      string          `json:"kind"`
	Type      string          `json:"type,omitempty"`
	Identity  string          `json:"identity"`
	Operation string          `json:"operation"`
	Before    json.RawMessage `json:"before,omitempty" swaggertype:"object"`
	After     json.RawMessage `json:"after,omitempty" swaggertype:"object"`
}

// ModuleCommitDiff compares a commit with its base.
type ModuleCommitDiff struct {
	Commit  ModuleCommit         `json:"commit"`
	Base    *ModuleCommit        `json:"base,omitempty"`
	Changes []ModuleCommitChange `json:"changes"`
	Entries []ModuleDiffEntry    `json:"entries"`
}
