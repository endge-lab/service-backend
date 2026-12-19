package workspace_module

import (
	"encoding/json"

	"github.com/endge-lab/service-backend/internal/api/http/respond"
	"github.com/endge-lab/service-backend/internal/api/http/v1/modules"
	"github.com/endge-lab/service-backend/internal/api/http/v1/shared"
	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	catalog "github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/gofiber/fiber/v2"
)

type Handler struct {
	usecase UseCase
}

func NewHandler(usecase UseCase) *Handler { return &Handler{usecase: usecase} }

// @Summary Подключённые модули рабочего пространства
// @Description Связи текущего рабочего пространства с общими модулями по identity. Подключение открывает экспорты редактору и компилятору и само по себе ничего не запускает.
// @ID listWorkspaceModules
// @Tags Модули рабочего пространства
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Success 200 {object} LinksResponse
// @Failure 401 {object} shared.ErrorResponse "Требуется аутентификация"
// @Failure 403 {object} shared.ErrorResponse "Нет доступа к рабочему пространству"
// @Security BearerAuth
// @Router /api/v1/workspace-modules [get]
func (h *Handler) list(c *fiber.Ctx) error {
	items, err := h.usecase.Links(c.UserContext())
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(LinksResponse{Items: items})
}

// @Summary Подключить модуль к рабочему пространству
// @Description Идемпотентно. Требует Workspace Admin в пользовательской сессии и If-Match с ревизией рабочего пространства (workspace.state.revision из /domain). Архивный модуль подключить нельзя.
// @ID connectWorkspaceModule
// @Tags Модули рабочего пространства
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Идентификатор модуля"
// @Param If-Match header string true "Ревизия рабочего пространства"
// @Success 200 {object} LinkResponse
// @Failure 403 {object} shared.ErrorResponse "Требуется Workspace Admin"
// @Failure 404 {object} shared.ErrorResponse "Модуль не найден"
// @Failure 409 {object} shared.ErrorResponse "Ревизия изменилась или модуль в архиве"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/workspace-modules/{identity} [put]
func (h *Handler) connect(c *fiber.Ctx) error { return h.setLink(c, true) }

// @Summary Отключить модуль от рабочего пространства
// @Description Идемпотентно и только для текущего рабочего пространства. Backend проверяет права и ревизию, но не ищет ссылки: Configurator блокирует отключение используемого модуля, компилятор диагностирует оставшиеся ссылки.
// @ID disconnectWorkspaceModule
// @Tags Модули рабочего пространства
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Идентификатор модуля"
// @Param If-Match header string true "Ревизия рабочего пространства"
// @Success 200 {object} LinkResponse
// @Failure 403 {object} shared.ErrorResponse "Требуется Workspace Admin"
// @Failure 409 {object} shared.ErrorResponse "Ревизия изменилась"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/workspace-modules/{identity} [delete]
func (h *Handler) disconnect(c *fiber.Ctx) error { return h.setLink(c, false) }

func (h *Handler) setLink(c *fiber.Ctx, connected bool) error {
	revision, err := shared.IfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	workspace, changed, err := h.usecase.SetLink(c.UserContext(), c.Params("identity"), connected, revision)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	response := LinkResponse{ModuleIdentity: c.Params("identity"), Connected: connected, Changed: changed, WorkspaceRevision: revision}
	if workspace != nil {
		response.WorkspaceRevision = workspace.Revision
	}
	c.Set(fiber.HeaderETag, shared.ETag(response.WorkspaceRevision))
	return c.JSON(response)
}

// @Summary Ссылки на модуль в текущем рабочем пространстве
// @Description Сохранённые ссылки module:entity в документах и настройках UI текущего рабочего пространства, включая ветки contextSwitch (conditional=true). Используется предупреждением перед отключением.
// @ID getWorkspaceModuleUsage
// @Tags Модули рабочего пространства
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Идентификатор модуля"
// @Success 200 {object} UsageResponse
// @Failure 404 {object} shared.ErrorResponse "Модуль не найден"
// @Security BearerAuth
// @Router /api/v1/workspace-modules/{identity}/usage [get]
func (h *Handler) usage(c *fiber.Ctx) error {
	items, err := h.usecase.WorkspaceUsage(c.UserContext(), c.Params("identity"))
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(UsageResponse{Items: items})
}

// @Summary Файл артефакта модуля для подписчика
// @Description Отдаёт module.js или module.css артефакта, на который ссылается ресурс текущего состояния или коммита модуля, подключённого к текущему рабочему пространству.
// @ID getWorkspaceModuleAsset
// @Tags Модули рабочего пространства
// @Produce text/javascript,text/css
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Идентификатор модуля"
// @Param artifact path string true "ID артефакта"
// @Param file path string true "Файл" Enums(module.js,module.css)
// @Success 200 {file} file "JavaScript или CSS"
// @Failure 404 {object} shared.ErrorResponse "Нет такого артефакта у подключённого модуля"
// @Security BearerAuth
// @Router /api/v1/workspace-modules/{identity}/artifacts/{artifact}/assets/{file} [get]
func (h *Handler) asset(c *fiber.Ctx) error {
	scope, ok := entities.WorkspaceAccessFromContext(c.UserContext())
	if !ok {
		return respond.WriteErrorResponse(c, domainerrors.InvalidInput("workspace_required", "Workspace context is required"))
	}
	data, err := h.usecase.ReadArtifactAsset(c.UserContext(), c.Params("identity"), c.Params("artifact"), c.Params("file"), scope.Workspace.ID)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return modules.SendAsset(c, c.Params("file"), data)
}

// @Summary Проверить план переноса в модуль
// @Description Выполняет все проверки «Вынести в модуль» (права обоих владельцев, ревизии, конфликт имён, вид документа, контракт) и откатывает транзакцию.
// @ID planModuleTransfer
// @Tags Модули рабочего пространства
// @Accept json
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Идентификатор модуля"
// @Param request body TransferRequest true "План переноса"
// @Success 200 {object} TransferResponse "dryRun=true"
// @Failure 400 {object} shared.ErrorResponse "Документ остаётся в рабочем пространстве"
// @Failure 403 {object} shared.ErrorResponse "Нужны администратор платформы и право записи"
// @Failure 409 {object} shared.ErrorResponse "Конфликт имени или ревизии"
// @Security BearerAuth
// @Router /api/v1/workspace-modules/{identity}/transfers/plan [post]
func (h *Handler) planTransfer(c *fiber.Ctx) error { return h.runTransfer(c, true) }

// @Summary Вынести документы в модуль
// @Description Атомарно меняет владельца документов на модуль с сохранением id и истории, применяет переписанные ссылки зависимых документов, подключает модуль и фиксирует коммит transfer в истории модуля. Перенесённые документы сразу видны всем подписчикам. Повтор с тем же requestId возвращает сохранённый результат.
// @ID transferToModule
// @Tags Модули рабочего пространства
// @Accept json
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Идентификатор модуля"
// @Param request body TransferRequest true "Подтверждённый план"
// @Success 201 {object} TransferResponse
// @Failure 400 {object} shared.ErrorResponse "Некорректный план"
// @Failure 403 {object} shared.ErrorResponse "Нужны администратор платформы и право записи"
// @Failure 409 {object} shared.ErrorResponse "Конфликт имени или ревизии; изменений нет"
// @Security BearerAuth
// @Router /api/v1/workspace-modules/{identity}/transfers [post]
func (h *Handler) transfer(c *fiber.Ctx) error { return h.runTransfer(c, false) }

func (h *Handler) runTransfer(c *fiber.Ctx, dryRun bool) error {
	var request catalog.TransferRequest
	if err := json.Unmarshal(c.Body(), &request); err != nil { // same JSON shape as TransferRequest
		return respond.WriteErrorResponse(c, domainerrors.InvalidInput("invalid_json", "Request body must be a transfer plan"))
	}
	result, err := h.usecase.Transfer(c.UserContext(), c.Params("identity"), request, dryRun)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	response := TransferResponse(result)
	if dryRun {
		return c.JSON(response)
	}
	return c.Status(fiber.StatusCreated).JSON(response)
}
