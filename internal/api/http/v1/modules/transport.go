package modules

import (
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/gofiber/fiber/v2"
)

type ListResponse struct {
	Items []entities.Module `json:"items"`
	Total int               `json:"total"`
}

type VersionResponse struct {
	entities.ModuleVersion
	ModuleArchived bool      `json:"moduleArchived"`
	ArchiveURL     string    `json:"archiveUrl"`
	Assets         AssetURLs `json:"assets"`
}

type AssetURLs struct {
	JS              string `json:"js,omitempty"`
	CSS             string `json:"css,omitempty"`
	TimelinePresets string `json:"timelinePresets,omitempty"`
}

type PatchRequest struct {
	NewIdentity *string `json:"newIdentity,omitempty" example:"airport-directory"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func setRevision(c *fiber.Ctx, value int64) {
	c.Set(fiber.HeaderETag, strconv.Quote(strconv.FormatInt(value, 10)))
}

func (h *Handler) readUpload(c *fiber.Ctx) ([]byte, error) {
	if err := h.usecase.AuthorizePublish(c.UserContext()); err != nil {
		return nil, err
	}
	header, err := c.FormFile("archive")
	if err != nil || header.Size == 0 || header.Size > maxArchiveSize {
		return nil, domainerrors.InvalidInput("module_archive_invalid", "A ZIP archive of at most 15 MiB is required")
	}
	file, err := header.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxArchiveSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxArchiveSize {
		return nil, domainerrors.InvalidInput("module_archive_invalid", "ZIP archive exceeds 15 MiB")
	}
	return data, nil
}

type CatalogResponse struct {
	Items []entities.ModuleCatalogItem `json:"items"`
	Total int                          `json:"total"`
}

type CreateRequest struct {
	Identity    string `json:"identity" validate:"required,max=128" example:"vocabs-service"`
	Name        string `json:"name" validate:"required,max=160" example:"Справочники"`
	Description string `json:"description" validate:"max=4000"`
}

type DetailResponse struct {
	entities.ModuleDetail
	Archived   bool                           `json:"archived"`
	LastCommit *entities.ModuleCommitRef      `json:"lastCommit,omitempty"`
	Exports    []entities.ModuleExportSummary `json:"exports"`
}

type FolderRequest struct {
	Identity       string          `json:"identity" validate:"required,max=160"`
	DisplayName    string          `json:"displayName" validate:"required,max=160"`
	Description    *string         `json:"description,omitempty"`
	ParentIdentity *string         `json:"parentIdentity,omitempty"`
	Meta           json.RawMessage `json:"meta,omitempty" swaggertype:"object"`
	Deleted        bool            `json:"deleted,omitempty"`
}

type ResourceRequest struct {
	Kind           string          `json:"kind" validate:"required,oneof=renderer timeline-preset" example:"renderer"`
	Contract       string          `json:"contract" validate:"required,max=160" example:"sfc-renderer:Table"`
	Label          string          `json:"label" validate:"required,max=160"`
	Description    *string         `json:"description,omitempty"`
	FolderIdentity *string         `json:"folderIdentity,omitempty"`
	ArtifactID     *string         `json:"artifactId,omitempty"`
	Entrypoint     *string         `json:"entrypoint,omitempty"`
	Definition     json.RawMessage `json:"definition,omitempty" swaggertype:"object"`
}

type CommitRequest struct {
	Message string `json:"message" validate:"required,max=2000" example:"Добавлен тип Airport"`
}

type CommitResponse struct {
	entities.ModuleCommit
	Created bool `json:"created"`
}

type CommitListResponse struct {
	Items []entities.ModuleCommit `json:"items"`
	Total int                     `json:"total"`
}

type ArtifactResponse struct {
	entities.ModuleArtifact
	Created bool `json:"created"`
}

type HistoryResponse struct {
	Items []entities.ModuleRevision `json:"items"`
}

type RevisionListResponse struct {
	Items []entities.ModuleRevision `json:"items"`
	Total int                       `json:"total"`
}

type RevisionRestoreResponse struct {
	Revision entities.ModuleRevision `json:"revision"`
}

type UsageResponse struct {
	Items []entities.ModuleUsageWorkspace `json:"items"`
	Total int                             `json:"total"`
}

func sequenceETag(c *fiber.Ctx, value int64) {
	c.Set(fiber.HeaderETag, strconv.Quote("module:"+strconv.FormatInt(value, 10)))
}

// sequenceIfMatch reads If-Match "module:<changeSequence>" (a bare number is accepted too).
func sequenceIfMatch(c *fiber.Ctx) (int64, error) {
	raw := strings.Trim(strings.TrimPrefix(strings.TrimSpace(c.Get(fiber.HeaderIfMatch)), "W/"), `"`)
	if raw == "" {
		return 0, domainerrors.New("precondition_required", "If-Match header is required", fiber.StatusPreconditionRequired)
	}
	value, err := strconv.ParseInt(strings.TrimPrefix(raw, "module:"), 10, 64)
	if err != nil || value < 0 {
		return 0, domainerrors.InvalidInput("if_match_invalid", "If-Match must be the module ETag module:<changeSequence>")
	}
	return value, nil
}
