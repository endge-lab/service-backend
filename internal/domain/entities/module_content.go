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
	// Delivered is set on published snapshots: the document is part of the runtime
	// closure delivered to subscribers. Drafts never expose it to consumers.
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

// ModuleCommit is one published state of a module.
type ModuleCommit struct {
	ID             string                `json:"id"`
	ParentCommitID *string               `json:"parentCommitId,omitempty"`
	Sequence       int64                 `json:"sequence"`
	DraftSequence  int64                 `json:"draftSequence"`
	Message        string                `json:"message"`
	Operation      string                `json:"operation"`
	RestoredFromID *string               `json:"restoredFromId,omitempty"`
	ContentHash    string                `json:"contentHash"`
	CreatedBy      Actor                 `json:"createdBy"`
	CreatedAt      time.Time             `json:"createdAt"`
	Current        bool                  `json:"current"`
	Changes        []ModuleCommitChange  `json:"changes,omitempty"`
	Snapshot       *ModuleCommitSnapshot `json:"-"`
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
	Archived        bool                  `json:"archived"`
	PublishedCommit *ModuleCommitRef      `json:"publishedCommit,omitempty"`
	Exports         []ModuleExportSummary `json:"exports"`
	Connected       *bool                 `json:"connected,omitempty"`
}

// ModuleCommitRef is the service identity of the current published state.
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

// ModulePublishedView is what a subscribed workspace receives in /domain.
type ModulePublishedView struct {
	Identity    string                      `json:"identity"`
	Name        string                      `json:"name"`
	Description string                      `json:"description"`
	Archived    bool                        `json:"archived"`
	Commit      *ModuleCommitRef            `json:"commit"`
	Folders     []ModuleFolder              `json:"folders"`
	Documents   map[string][]map[string]any `json:"documents"`
	Resources   []ModulePublishedResource   `json:"resources"`
}

// ModulePublishedResource adds delivery addresses to an exported resource.
type ModulePublishedResource struct {
	ModuleResource
	Reference string                   `json:"reference"`
	Artifact  *ModulePublishedArtifact `json:"artifact,omitempty"`
}

// ModulePublishedArtifact addresses the immutable code of a resource.
type ModulePublishedArtifact struct {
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

// ModuleDraftState is the editable draft of a module for platform admins.
type ModuleDraftState struct {
	Module                Module           `json:"module"`
	Archived              bool             `json:"archived"`
	DraftSequence         int64            `json:"draftSequence"`
	PublishedCommit       *ModuleCommit    `json:"publishedCommit,omitempty"`
	HasUnpublishedChanges bool             `json:"hasUnpublishedChanges"`
	Folders               []ModuleFolder   `json:"folders"`
	Documents             []ModuleDocument `json:"documents"`
	Resources             []ModuleResource `json:"resources"`
	Artifacts             []ModuleArtifact `json:"artifacts"`
}

// ModuleDocumentRevision is one entry of the history of a module document.
type ModuleDocumentRevision struct {
	Revision        int       `json:"revision"`
	Operation       string    `json:"operation"`
	OriginWorkspace *string   `json:"originWorkspace,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	CreatedBy       Actor     `json:"createdBy"`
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
