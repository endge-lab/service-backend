package mcp

import (
	"context"

	api "github.com/endge-lab/service-backend/internal/api/http/v1/workspace_module"
	"github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type moduleLinkInput struct {
	Workspace string `json:"workspace"`
	Identity  string `json:"identity" jsonschema:"Identity модуля"`
	Revision  int    `json:"revision" jsonschema:"Текущая revision рабочего пространства из endge_list_workspaces"`
}
type moduleTransferInput struct {
	Workspace string                  `json:"workspace"`
	Identity  string                  `json:"identity" jsonschema:"Модуль назначения"`
	Plan      modules.TransferRequest `json:"plan" jsonschema:"Перенос из workspace. UUID requestId, expectedChangeSequence модуля, документы и зависимые Source с их revision."`
}

func (t *tools) registerModuleLinks(s *mcp.Server) {
	moduleTool(t, s, "connect_workspace_module", "Подключить общий модуль к workspace по revision рабочего пространства.", mutating("Подключить модуль", true), func(ctx context.Context, in moduleLinkInput) (any, error) {
		return t.setModuleLink(ctx, in, true)
	})
	if t.allowed.delete {
		moduleTool(t, s, "disconnect_workspace_module", "Отключить модуль. Сначала устраните ссылки в этом workspace.", mutating("Отключить модуль", true), func(ctx context.Context, in moduleLinkInput) (any, error) {
			return t.setModuleLink(ctx, in, false)
		})
	}
}
func (t *tools) setModuleLink(ctx context.Context, in moduleLinkInput, connected bool) (any, error) {
	ctx, err := t.workspaceContext(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	if !connected {
		refs, err := t.useCases.Modules.WorkspaceUsage(ctx, in.Identity)
		if err != nil {
			return nil, err
		}
		if len(refs) > 0 {
			return nil, invalidModuleInput("Workspace still references this module. Check endge_module_usage first.")
		}
	}
	w, changed, err := t.useCases.Modules.SetLink(ctx, in.Identity, connected, in.Revision)
	if err != nil {
		return nil, err
	}
	result := api.LinkResponse{ModuleIdentity: in.Identity, Connected: connected, Changed: changed, WorkspaceRevision: in.Revision}
	if w != nil {
		result.WorkspaceRevision = w.Revision
	}
	return result, nil
}

func (t *tools) registerModuleTransfer(s *mcp.Server) {
	moduleTool(t, s, "plan_module_transfer", "Проверить перенос из workspace в модуль в транзакции с откатом. Проверьте все rewrites и покажите план пользователю.", readOnly("Проверить перенос в модуль"), func(ctx context.Context, in moduleTransferInput) (any, error) {
		return t.runModuleTransfer(ctx, in, true)
	})
	moduleTool(t, s, "transfer_to_module", "Применить подтверждённый план целиком, подключить модуль и создать коммит. Не меняйте requestId при повторе того же запроса.", mutating("Перенести в модуль", true), func(ctx context.Context, in moduleTransferInput) (any, error) {
		return t.runModuleTransfer(ctx, in, false)
	})
}
func (t *tools) runModuleTransfer(ctx context.Context, in moduleTransferInput, dryRun bool) (any, error) {
	ctx, err := t.workspaceContext(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	if _, _, err = shared.CommitContext(ctx); err != nil {
		return nil, err
	}
	return t.useCases.Modules.Transfer(ctx, in.Identity, in.Plan, dryRun)
}
