package mcp

import (
	"context"
	"encoding/base64"
	"slices"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// moduleTool keeps typed schemas and the standard MCP error contract on every operation.
func moduleTool[I any](t *tools, s *mcp.Server, name, description string, annotations *mcp.ToolAnnotations, run func(context.Context, I) (any, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: "endge_" + name, Description: description, Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, any, error) {
		value, err := run(ctx, in)
		if err != nil {
			return errorResult(t.logger, "endge_"+name, err)
		}
		return jsonResult(value)
	})
}

type modulePage struct {
	Identity string `json:"identity" jsonschema:"Identity модуля"`
	Limit    int    `json:"limit,omitempty" jsonschema:"По умолчанию 50, максимум 200"`
	Offset   int    `json:"offset,omitempty"`
}

func (p *modulePage) validate() error {
	if p.Limit == 0 {
		p.Limit = 50
	}
	if p.Offset < 0 || p.Limit < 1 || p.Limit > 200 {
		return invalidModuleInput("Expected limit 1..200 and non-negative offset")
	}
	return nil
}

func invalidModuleInput(message string) error {
	return domainerrors.InvalidInput("common.invalid_input", message)
}

type moduleDocumentsInput struct {
	modulePage
	Collection     string `json:"collection,omitempty"`
	IncludeDeleted bool   `json:"includeDeleted,omitempty"`
}
type moduleDocumentInput struct {
	Identity   string `json:"identity" jsonschema:"Identity модуля"`
	Collection string `json:"collection" jsonschema:"Например types или components"`
	Document   string `json:"document" jsonschema:"Локальный identity документа без префикса модуля"`
}
type moduleHistoryInput struct {
	modulePage
	Kind   string `json:"kind,omitempty"`
	Type   string `json:"type,omitempty"`
	Entity string `json:"entity,omitempty" jsonschema:"ID сущности"`
	After  int64  `json:"after,omitempty"`
	UpTo   int64  `json:"upTo,omitempty"`
}
type moduleDiffInput struct {
	Identity string `json:"identity"`
	CommitID string `json:"commitId"`
	Against  string `json:"against,omitempty" jsonschema:"ID другого коммита, по умолчанию родитель"`
}
type moduleRevisionInput struct {
	Identity   string `json:"identity"`
	RevisionID string `json:"revisionId"`
}
type moduleArtifactInput struct {
	Identity   string `json:"identity"`
	ArtifactID string `json:"artifactId"`
	File       string `json:"file" jsonschema:"module.js или module.css"`
}
type moduleVersionInput struct {
	Identity string `json:"identity"`
	Version  string `json:"version"`
	File     string `json:"file,omitempty" jsonschema:"archive.zip, module.js, module.css или timeline-presets.json. Без file только метаданные."`
}

func (t *tools) registerModuleReads(s *mcp.Server) {
	m := t.useCases.Modules
	moduleTool(t, s, "list_module_archive", "Карточки архивных общих модулей с revision.", readOnly("Архив модулей"), func(ctx context.Context, _ moduleListInput) (any, error) {
		items, err := m.Catalog(ctx, true)
		return map[string]any{"items": items, "total": len(items)}, err
	})
	moduleTool(t, s, "get_module_state", "Полное текущее состояние, включая внутренние документы с data, папки, ресурсы, артефакты и changeSequence. Не требует подключения к workspace.", readOnly("Состояние модуля"), func(ctx context.Context, in moduleInput) (any, error) { return m.State(ctx, in.Identity) })
	moduleTool(t, s, "list_module_documents", "Список документов модуля без data. Для чтения содержимого вызовите endge_get_module_document.", readOnly("Документы модуля"), func(ctx context.Context, in moduleDocumentsInput) (any, error) {
		if err := in.validate(); err != nil {
			return nil, err
		}
		if in.Collection != "" && !slices.Contains(entities.ModuleDocumentCollections, in.Collection) {
			return nil, invalidModuleInput("Unsupported module collection")
		}
		docs, err := m.Documents(ctx, in.Identity, in.IncludeDeleted)
		if err != nil {
			return nil, err
		}
		items := []map[string]any{}
		total := 0
		for _, d := range docs {
			if in.Collection != "" && d.Type != in.Collection {
				continue
			}
			total++
			if total <= in.Offset || len(items) >= in.Limit {
				continue
			}
			items = append(items, map[string]any{"identity": d.Identity, "type": d.Type, "displayName": d.DisplayName, "folderIdentity": d.FolderIdentity, "exported": d.Exported, "revision": d.Revision, "deletedAt": d.DeletedAt, "id": d.ID})
		}
		return map[string]any{"items": items, "total": total, "collections": entities.ModuleDocumentCollections}, nil
	})
	moduleTool(t, s, "get_module_document", "Документ модуля, включая удалённый. Исходный текст в data.source, номер версии в revision.", readOnly("Документ модуля"), func(ctx context.Context, in moduleDocumentInput) (any, error) {
		return m.Document(ctx, in.Identity, in.Collection, in.Document)
	})
	moduleTool(t, s, "module_document_history", "Ревизии документа, включая историю до переноса из workspace.", readOnly("История документа модуля"), func(ctx context.Context, in moduleDocumentInput) (any, error) {
		items, err := m.DocumentHistory(ctx, in.Identity, in.Collection, in.Document)
		return map[string]any{"items": items}, err
	})
	moduleTool(t, s, "list_module_revisions", "Ревизии модуля. Для проверки перед коммитом задайте after равным changeSequence последнего коммита.", readOnly("Ревизии модуля"), func(ctx context.Context, in moduleHistoryInput) (any, error) {
		if err := in.validate(); err != nil {
			return nil, err
		}
		items, total, err := m.Revisions(ctx, in.Identity, entities.ModuleRevisionFilter{Kind: in.Kind, Type: in.Type, EntityID: in.Entity, AfterSequence: in.After, UpToSequence: in.UpTo, Limit: in.Limit, Offset: in.Offset})
		return map[string]any{"items": items, "total": total}, err
	})
	moduleTool(t, s, "get_module_revision", "Прочитать снимок конкретной ревизии без отката.", readOnly("Ревизия модуля"), func(ctx context.Context, in moduleRevisionInput) (any, error) {
		return m.Revision(ctx, in.Identity, in.RevisionID)
	})
	moduleTool(t, s, "list_module_commits", "Коммиты модуля от новых к старым.", readOnly("Коммиты модуля"), func(ctx context.Context, in modulePage) (any, error) {
		if err := in.validate(); err != nil {
			return nil, err
		}
		items, total, err := m.Commits(ctx, in.Identity, in.Limit, in.Offset)
		return map[string]any{"items": items, "total": total}, err
	})
	moduleTool(t, s, "module_commit_diff", "Сравнить коммит с родителем или другим коммитом.", readOnly("Сравнение коммитов модуля"), func(ctx context.Context, in moduleDiffInput) (any, error) {
		return m.CommitDiff(ctx, in.Identity, in.CommitID, in.Against)
	})
	moduleTool(t, s, "get_module_artifact_asset", "Прочитать файл артефакта как Base64, без выполнения кода.", readOnly("Файл артефакта"), func(ctx context.Context, in moduleArtifactInput) (any, error) {
		data, err := m.ReadArtifactAsset(ctx, in.Identity, in.ArtifactID, in.File, "")
		return moduleFile(data, err)
	})
	moduleTool(t, s, "list_module_versions", "Карточка и опубликованные версии ZIP прежнего формата.", readOnly("Версии ZIP"), func(ctx context.Context, in moduleInput) (any, error) { return m.Detail(ctx, in.Identity) })
	moduleTool(t, s, "get_module_version", "Метаданные версии либо её файл в Base64.", readOnly("Версия ZIP"), func(ctx context.Context, in moduleVersionInput) (any, error) {
		v, err := m.Version(ctx, in.Identity, in.Version, in.File != "")
		if err != nil || in.File == "" {
			return v, err
		}
		if in.File == "archive.zip" {
			return moduleFile(v.Archive, nil)
		}
		return moduleFile(m.ReadAsset(v.Archive, in.File))
	})
}
func moduleFile(data []byte, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"base64": base64.StdEncoding.EncodeToString(data), "size": len(data)}, nil
}
