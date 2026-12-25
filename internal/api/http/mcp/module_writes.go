package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	api "github.com/endge-lab/service-backend/internal/api/http/v1/modules"
	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type moduleCreateInput struct {
	Identity    string `json:"identity" jsonschema:"Identity модуля в kebab-case"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}
type moduleCardInput struct {
	Identity string `json:"identity"`
	Revision int64  `json:"revision" jsonschema:"Текущая revision карточки модуля"`
}
type modulePatchInput struct {
	moduleCardInput
	NewIdentity *string `json:"newIdentity,omitempty" jsonschema:"Новый identity только по явной просьбе для модуля без зависимостей. В identity укажите текущее значение."`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}
type moduleCreateDocumentInput struct {
	Identity   string         `json:"identity"`
	Collection string         `json:"collection"`
	Data       map[string]any `json:"data" jsonschema:"Поля REST-документа в одном объекте, включая identity, displayName, source и его версию, exported"`
}
type modulePatchDocumentInput struct {
	moduleDocumentInput
	Revision int            `json:"revision"`
	Changes  map[string]any `json:"changes" jsonschema:"Только изменяемые поля, в том числе exported. Для удаления используйте endge_delete_module_document."`
}
type moduleDeleteDocumentInput struct {
	moduleDocumentInput
	Revision int `json:"revision"`
}
type moduleFolderInput struct {
	Identity       string         `json:"identity"`
	Folder         string         `json:"folder,omitempty" jsonschema:"Текущий identity папки. При создании не задавать."`
	Revision       int            `json:"revision" jsonschema:"0 для создания, текущая revision для изменения"`
	FolderIdentity string         `json:"folderIdentity" jsonschema:"Итоговый identity папки"`
	DisplayName    string         `json:"displayName"`
	Description    *string        `json:"description,omitempty"`
	ParentIdentity *string        `json:"parentIdentity,omitempty"`
	Meta           map[string]any `json:"meta,omitempty"`
}
type moduleDeleteFolderInput struct {
	Identity string `json:"identity"`
	Folder   string `json:"folder"`
	Revision int    `json:"revision"`
}
type moduleResourceKey struct {
	Identity string `json:"identity"`
	Export   string `json:"export" jsonschema:"Имя экспорта ресурса"`
	Revision int    `json:"revision" jsonschema:"0 только для создания, иначе текущая revision"`
}
type moduleResourceInput struct {
	moduleResourceKey
	Kind           string         `json:"kind" jsonschema:"renderer или timeline-preset"`
	Contract       string         `json:"contract"`
	Label          string         `json:"label"`
	Description    *string        `json:"description,omitempty"`
	FolderIdentity *string        `json:"folderIdentity,omitempty"`
	ArtifactID     *string        `json:"artifactId,omitempty"`
	Entrypoint     *string        `json:"entrypoint,omitempty"`
	Definition     map[string]any `json:"definition,omitempty"`
}
type moduleUploadInput struct {
	Identity string `json:"identity"`
	Archive  string `json:"archiveBase64" jsonschema:"Содержимое ZIP в стандартном Base64. Не путь или URL."`
}
type moduleCommitInput struct {
	Identity string `json:"identity"`
	Expected int64  `json:"expectedChangeSequence" jsonschema:"changeSequence из endge_get_module_state"`
	Message  string `json:"message"`
}
type moduleRestoreCommitInput struct {
	Identity string `json:"identity"`
	Expected int64  `json:"expectedChangeSequence"`
	CommitID string `json:"commitId"`
}
type moduleRestoreRevisionInput struct {
	moduleRevisionInput
	Expected int64 `json:"expectedChangeSequence"`
}

func (in moduleUploadInput) decode() ([]byte, error) {
	if len(in.Archive) == 0 || len(in.Archive) > base64.StdEncoding.EncodedLen(modules.MaxArchiveSize) {
		return nil, invalidModuleInput("Expected a Base64 ZIP of at most 15 MiB decoded")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(in.Archive)
	if err != nil {
		return nil, invalidModuleInput("Invalid Base64 ZIP")
	}
	return data, nil
}

func moduleDocumentData(data map[string]any) (json.RawMessage, error) {
	if len(data) == 0 {
		return nil, invalidModuleInput("Document fields are required")
	}
	if _, ok := data["deleted"]; ok {
		return nil, invalidModuleInput("Use the explicit module document delete or restore tool")
	}
	if v, ok := data["exported"]; ok {
		if _, valid := v.(bool); !valid {
			return nil, invalidModuleInput("exported must be boolean")
		}
	}
	return json.Marshal(data)
}

func (t *tools) registerModuleWrites(s *mcp.Server) {
	m := t.useCases.Modules
	moduleTool(t, s, "create_module", "Создать пустой общий модуль на всём Backend.", mutating("Создать модуль", false), func(ctx context.Context, in moduleCreateInput) (any, error) {
		return m.CreateEmpty(ctx, entities.Module{Identity: in.Identity, Name: in.Name, Description: in.Description})
	})
	moduleTool(t, s, "update_module", "Изменить название, описание или идентификатор по revision карточки. Перед сменой идентификатора проверьте endge_module_usage. При наличии зависимостей переименование заблокировано.", mutating("Изменить модуль", false), func(ctx context.Context, in modulePatchInput) (any, error) {
		if in.Revision <= 0 {
			return nil, shared.PreconditionRequired()
		}
		if in.Name == nil && in.Description == nil && in.NewIdentity == nil {
			return nil, invalidModuleInput("Provide name, description or newIdentity")
		}
		return m.Patch(ctx, in.Identity, in.Revision, in.Name, in.Description, in.NewIdentity)
	})
	moduleTool(t, s, "restore_module", "Восстановить модуль из архива по revision карточки.", mutating("Восстановить модуль", true), func(ctx context.Context, in moduleCardInput) (any, error) {
		if in.Revision <= 0 {
			return nil, shared.PreconditionRequired()
		}
		return m.SetDeleted(ctx, in.Identity, in.Revision, false)
	})
	moduleTool(t, s, "create_module_document", "Создать документ внутри модуля. Формат данных как для workspace плюс exported. Экспорты доступны подписчикам сразу.", mutating("Создать документ модуля", false), func(ctx context.Context, in moduleCreateDocumentInput) (any, error) {
		raw, err := moduleDocumentData(in.Data)
		if err != nil {
			return nil, err
		}
		return m.CreateDocument(ctx, in.Identity, in.Collection, raw)
	})
	moduleTool(t, s, "update_module_document", "Обновить документ модуля по revision. Передавайте source и версию формата в changes на одном уровне. Проверьте потребителей до изменения.", mutating("Изменить документ модуля", true), func(ctx context.Context, in modulePatchDocumentInput) (any, error) {
		raw, err := moduleDocumentData(in.Changes)
		if err != nil {
			return nil, err
		}
		return m.PatchDocument(ctx, in.Identity, in.Collection, in.Document, raw, in.Revision)
	})
	moduleTool(t, s, "restore_module_document", "Вернуть удалённый документ по его текущей revision.", mutating("Вернуть документ", false), func(ctx context.Context, in moduleDeleteDocumentInput) (any, error) {
		return m.PatchDocument(ctx, in.Identity, in.Collection, in.Document, []byte(`{"deleted":false}`), in.Revision)
	})
	moduleTool(t, s, "save_module_folder", "Создать или заменить папку целиком. Без parentIdentity папка попадает в корень.", mutating("Сохранить папку", true), func(ctx context.Context, in moduleFolderInput) (any, error) {
		if in.Revision < 0 || (in.Revision == 0) != (in.Folder == "") {
			return nil, shared.PreconditionRequired()
		}
		value := entities.ModuleFolder{ID: in.Folder, Identity: in.FolderIdentity, DisplayName: in.DisplayName, Description: in.Description, ParentIdentity: in.ParentIdentity}
		if in.Meta != nil {
			raw, err := json.Marshal(in.Meta)
			if err != nil {
				return nil, err
			}
			value.Meta = raw
		}
		return m.SaveFolder(ctx, in.Identity, value, in.Revision, false)
	})
	moduleTool(t, s, "save_module_resource", "Создать или заменить экспорт ресурса целиком. Для renderer используйте artifactId и entrypoint, для декларативного пресета — definition.", mutating("Сохранить ресурс", true), func(ctx context.Context, in moduleResourceInput) (any, error) {
		if in.Revision < 0 {
			return nil, shared.PreconditionRequired()
		}
		value := entities.ModuleResource{ID: in.Export, Kind: in.Kind, Contract: in.Contract, Label: in.Label, Description: in.Description, FolderIdentity: in.FolderIdentity, ArtifactID: in.ArtifactID, Entrypoint: in.Entrypoint}
		if in.Definition != nil {
			raw, err := json.Marshal(in.Definition)
			if err != nil {
				return nil, err
			}
			value.Definition = raw
		}
		return m.SaveResource(ctx, in.Identity, value, in.Revision, false)
	})
	moduleTool(t, s, "upload_module_artifact", "Загрузить ZIP формата 3 (manifest.json, module.js, опционально module.css). Только по явному поручению. Возвращает id артефакта.", mutating("Загрузить код модуля", true), func(ctx context.Context, in moduleUploadInput) (any, error) {
		data, err := in.decode()
		if err != nil {
			return nil, err
		}
		a, created, err := m.UploadArtifact(ctx, in.Identity, data)
		return api.ArtifactResponse{ModuleArtifact: a, Created: created}, err
	})
	if t.allowed.delete {
		t.registerModuleDeletes(s)
	}
	if t.allowed.commit {
		t.registerModuleCommits(s)
	}
}
func (t *tools) registerModuleDeletes(s *mcp.Server) {
	m := t.useCases.Modules
	moduleTool(t, s, "archive_module", "Архивировать общий модуль по revision. Сначала проверьте endge_module_usage.", mutating("Архивировать модуль", true), func(ctx context.Context, in moduleCardInput) (any, error) {
		if in.Revision <= 0 {
			return nil, shared.PreconditionRequired()
		}
		return m.SetDeleted(ctx, in.Identity, in.Revision, true)
	})
	moduleTool(t, s, "delete_module_document", "Мягкое удаление документа по revision.", mutating("Удалить документ модуля", true), func(ctx context.Context, in moduleDeleteDocumentInput) (any, error) {
		return m.PatchDocument(ctx, in.Identity, in.Collection, in.Document, []byte(`{"deleted":true}`), in.Revision)
	})
	moduleTool(t, s, "delete_module_folder", "Удалить папку с переносом её содержимого по правилам Backend.", mutating("Удалить папку", true), func(ctx context.Context, in moduleDeleteFolderInput) (any, error) {
		if in.Revision <= 0 {
			return nil, shared.PreconditionRequired()
		}
		state, err := m.State(ctx, in.Identity)
		if err != nil {
			return nil, err
		}
		for _, f := range state.Folders {
			if f.Identity == in.Folder {
				f.ID = in.Folder
				return m.SaveFolder(ctx, in.Identity, f, in.Revision, true)
			}
		}
		return nil, domainerrors.NotFound("module_entity_not_found", "Module folder not found")
	})
	moduleTool(t, s, "delete_module_resource", "Удалить экспорт ресурса по revision.", mutating("Удалить ресурс", true), func(ctx context.Context, in moduleResourceKey) (any, error) {
		if in.Revision <= 0 {
			return nil, shared.PreconditionRequired()
		}
		return m.SaveResource(ctx, in.Identity, entities.ModuleResource{ID: in.Export}, in.Revision, true)
	})
}
func (t *tools) registerModuleCommits(s *mcp.Server) {
	m := t.useCases.Modules
	moduleTool(t, s, "commit_module", "Зафиксировать текущее состояние в истории после проверки изменений. Используйте changeSequence, не revision карточки.", mutating("Создать коммит модуля", false), func(ctx context.Context, in moduleCommitInput) (any, error) {
		if strings.TrimSpace(in.Message) == "" {
			return nil, invalidModuleInput("A commit message is required")
		}
		v, created, err := m.Commit(ctx, in.Identity, in.Expected, in.Message)
		return api.CommitResponse{ModuleCommit: v, Created: created}, err
	})
	moduleTool(t, s, "publish_module_version", "Опубликовать неизменяемую версию ZIP прежнего формата в существующем модуле.", mutating("Опубликовать версию ZIP", true), func(ctx context.Context, in moduleUploadInput) (any, error) {
		data, err := in.decode()
		if err != nil {
			return nil, err
		}
		return m.Publish(ctx, in.Identity, data)
	})
	if !t.allowed.delete {
		return
	}
	moduleTool(t, s, "restore_module_commit", "Восстановить состояние из коммита с созданием нового коммита.", mutating("Откатить модуль", true), func(ctx context.Context, in moduleRestoreCommitInput) (any, error) {
		return m.RestoreCommit(ctx, in.Identity, in.CommitID, in.Expected)
	})
	moduleTool(t, s, "restore_module_revision", "Восстановить отдельную ревизию объекта в модуле.", mutating("Откатить объект", true), func(ctx context.Context, in moduleRestoreRevisionInput) (any, error) {
		return m.RestoreRevision(ctx, in.Identity, in.RevisionID, in.Expected)
	})
	t.registerModuleTransfer(s)
}
