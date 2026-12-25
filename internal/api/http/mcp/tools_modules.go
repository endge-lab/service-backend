package mcp

import (
	"context"

	catalog "github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type moduleListInput struct{}

type moduleInput struct {
	Identity string `json:"identity" jsonschema:"Identity общего модуля, например vocabs-service"`
}

type moduleUsageInput struct {
	Identity  string `json:"identity" jsonschema:"Identity общего модуля"`
	Workspace string `json:"workspace,omitempty" jsonschema:"Фильтр по workspace; токен на один workspace видит только его"`
	Target    string `json:"target,omitempty" jsonschema:"Фильтр по ссылке module:entity, например slot-ui:compact-table"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Размер страницы (по умолчанию 50, максимум 200)"`
	Offset    int    `json:"offset,omitempty" jsonschema:"Смещение страницы"`
}

type moduleLinksInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Identity workspace. Можно опустить для токена на один workspace"`
}

func (t *tools) registerModuleTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "endge_list_modules",
		Description: "Общий каталог модулей Backend: identity, название, архивный статус, последний коммит истории и публичные экспорты текущего состояния (module:entity, вид, контракт). Source не возвращается. Документы подключённых модулей читайте через endge_get_workspace (modules[]).",
		Annotations: readOnly("Каталог общих модулей"),
	}, t.listModules)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "endge_get_module",
		Description: "Карточка общего модуля с экспортами для ссылок type('m:X'), query('m:x'), composition('m:x') и resource('m:export').",
		Annotations: readOnly("Общий модуль"),
	}, t.getModule)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "endge_module_usage",
		Description: "Где используется модуль: подключения и сохранённые ссылки в документах и настройках UI доступных вам workspace. Пустой references означает подключение без использования. Недоступные workspace не раскрываются.",
		Annotations: readOnly("Использование модуля"),
	}, t.moduleUsage)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "endge_list_workspace_modules",
		Description: "Модули, подключённые к workspace. Подключение открывает экспорты редактору и компилятору и само ничего не запускает.",
		Annotations: readOnly("Подключённые модули"),
	}, t.listWorkspaceModules)
	if t.allowed.modules {
		t.registerModuleReads(server)
		if t.allowed.write {
			t.registerModuleWrites(server)
		}
	}
	if (t.allowed.modules && t.allowed.write) || (!t.allowed.token && t.allowed.commit) {
		t.registerModuleLinks(server)
	}
}

func (t *tools) listModules(ctx context.Context, _ *mcp.CallToolRequest, _ moduleListInput) (*mcp.CallToolResult, any, error) {
	items, err := t.useCases.Modules.Catalog(ctx, false)
	if err != nil {
		return errorResult(t.logger, "endge_list_modules", err)
	}
	return jsonResult(map[string]any{"items": items, "total": len(items)})
}

func (t *tools) getModule(ctx context.Context, _ *mcp.CallToolRequest, in moduleInput) (*mcp.CallToolResult, any, error) {
	item, err := t.useCases.Modules.CatalogItem(ctx, in.Identity)
	if err != nil {
		return errorResult(t.logger, "endge_get_module", err)
	}
	return jsonResult(item)
}

func (t *tools) moduleUsage(ctx context.Context, _ *mcp.CallToolRequest, in moduleUsageInput) (*mcp.CallToolResult, any, error) {
	page, err := t.useCases.Modules.Usage(ctx, in.Identity, catalog.UsageQuery{Workspace: in.Workspace, Target: in.Target, Limit: in.Limit, Offset: in.Offset})
	if err != nil {
		return errorResult(t.logger, "endge_module_usage", err)
	}
	return jsonResult(page)
}

func (t *tools) listWorkspaceModules(ctx context.Context, _ *mcp.CallToolRequest, in moduleLinksInput) (*mcp.CallToolResult, any, error) {
	ctx, err := t.workspaceContext(ctx, in.Workspace)
	if err != nil {
		return errorResult(t.logger, "endge_list_workspace_modules", err)
	}
	items, err := t.useCases.Modules.Links(ctx)
	if err != nil {
		return errorResult(t.logger, "endge_list_workspace_modules", err)
	}
	return jsonResult(map[string]any{"items": items})
}
