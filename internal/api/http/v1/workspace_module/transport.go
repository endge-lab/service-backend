package workspace_module

import "github.com/endge-lab/service-backend/internal/domain/entities"

type LinksResponse struct {
	Items []entities.ModuleLink `json:"items"`
}

type LinkResponse struct {
	ModuleIdentity    string `json:"moduleIdentity"`
	Connected         bool   `json:"connected"`
	Changed           bool   `json:"changed"`
	WorkspaceRevision int    `json:"workspaceRevision,omitempty"`
}

type UsageResponse struct {
	Items []entities.ModuleUsageReference `json:"items"`
}

// TransferDocument selects a workspace document for "Move to module".
type TransferDocument struct {
	Type     string `json:"type" example:"types"`
	Identity string `json:"identity" example:"Airport"`
	Revision int    `json:"revision" example:"3"`
	Exported bool   `json:"exported" example:"true"`
}

// TransferRewrite is the new Source of a dependent workspace document.
type TransferRewrite struct {
	Type     string `json:"type" example:"compositions"`
	Identity string `json:"identity" example:"airport-board"`
	Revision int    `json:"revision" example:"7"`
	Source   string `json:"source"`
}

// TransferRequest is the confirmed transfer plan.
type TransferRequest struct {
	RequestID        string             `json:"requestId" format:"uuid"`
	ExpectedSequence int64              `json:"expectedChangeSequence" example:"12"`
	TargetFolder     *string            `json:"targetFolder,omitempty" example:"airports"`
	Message          string             `json:"message,omitempty"`
	Documents        []TransferDocument `json:"documents"`
	Rewrites         []TransferRewrite  `json:"rewrites"`
}

// TransferResponse is the transfer result; dryRun=true for /plan.
type TransferResponse struct {
	Commit    entities.ModuleCommit `json:"commit"`
	Moved     []string              `json:"moved"`
	Rewritten []string              `json:"rewritten"`
	Connected bool                  `json:"connected"`
	DryRun    bool                  `json:"dryRun"`
}
