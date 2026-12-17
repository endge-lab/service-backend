package mcp

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/endge-lab/service-backend/internal/api/http/v1/document_move"
	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type moveDocumentInput struct {
	Collection string `json:"collection" jsonschema:"Коллекция документа: types, queries, components и др., кроме folders и фасетов"`
	Identity   string `json:"identity" jsonschema:"Identity документа"`
	Revision   int    `json:"revision" jsonschema:"Текущая revision документа (поле revision из endge_list_documents)"`
}

type moveInput struct {
	Documents      []moveDocumentInput `json:"documents" jsonschema:"Документы для переноса, от 1 до 500"`
	FolderIdentity string              `json:"folderIdentity" jsonschema:"Identity папки назначения"`
	Placement      string              `json:"placement,omitempty" jsonschema:"frontend (по умолчанию) — папка коллекции folderIdentity, workspace — общая папка для документов разных коллекций (workspaceFolderIdentity)"`
	Workspace      string              `json:"workspace,omitempty" jsonschema:"Identity workspace. Можно опустить для токена на один workspace"`
}

func (t *tools) registerMoveTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "endge_move_documents",
		Description: "Переносит до 500 документов в одну папку одной транзакцией (как REST POST /api/v1/domain/documents/move): при любой ошибке не переносится ни один. Для каждого документа нужна текущая revision. Саму папку переносит endge_update_document с полем parentIdentity. Возвращает число перенесённых и новые revision.",
		Annotations: mutating("Перенести документы в папку", false),
		InputSchema: inputSchema[moveInput](func(p map[string]*jsonschema.Schema) {
			minimum, maximum := 1, 500
			// Срез Go выводится как null | array, а пропущенный список — ошибка.
			p["documents"].Types, p["documents"].Type = nil, "array"
			p["documents"].MinItems, p["documents"].MaxItems = &minimum, &maximum
			p["placement"].Enum = []any{"frontend", "workspace"}
			p["placement"].Default = rawDefault("frontend")
			item := p["documents"].Items.Properties
			t.writeCollectionProperty(item)
			item["collection"].Enum = slices.DeleteFunc(item["collection"].Enum, func(value any) bool {
				name, _ := value.(string)
				return name == entities.CollectionFolders || slices.Contains(entities.FacetCollections, name)
			})
			minimumRevision := float64(1)
			item["revision"].Minimum = &minimumRevision
		}),
	}, t.moveDocuments)
}

func (t *tools) moveDocuments(ctx context.Context, _ *mcp.CallToolRequest, in moveInput) (*mcp.CallToolResult, any, error) {
	const tool = "endge_move_documents"
	ctx, err := t.workspaceContext(ctx, in.Workspace)
	if err != nil {
		return errorResult(t.logger, tool, err)
	}
	request := document_move.MoveRequest{
		Documents:      make([]document_move.MoveDocumentRequest, 0, len(in.Documents)),
		FolderIdentity: in.FolderIdentity,
		Placement:      in.Placement,
	}
	if request.Placement == "" {
		request.Placement = "frontend"
	}
	for _, item := range in.Documents {
		request.Documents = append(request.Documents, document_move.MoveDocumentRequest{
			Collection: item.Collection, Identity: item.Identity, ExpectedRevision: item.Revision,
		})
	}
	payload, _ := json.Marshal(request)
	input, err := t.contracts.MoveDocuments(payload)
	if err != nil {
		return errorResult(t.logger, tool, err)
	}
	result, err := t.useCases.Moves.MoveDocuments(ctx, input)
	if err != nil {
		return errorResult(t.logger, tool, err)
	}
	items := make([]map[string]any, 0, len(result.Documents))
	for _, item := range result.Documents {
		items = append(items, map[string]any{"collection": item.Collection, "identity": item.Document.Identity, "revision": item.Document.Revision})
	}
	return jsonResult(map[string]any{"moved": result.Moved, "folderIdentity": input.FolderIdentity, "documents": items})
}
