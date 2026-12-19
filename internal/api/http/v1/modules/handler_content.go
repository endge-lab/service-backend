package modules

import (
	"encoding/json"

	"github.com/endge-lab/service-backend/internal/api/http/respond"
	"github.com/endge-lab/service-backend/internal/api/http/v1/shared"
	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	catalog "github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/gofiber/fiber/v2"
)

// @Summary Черновик общего модуля
// @Description Редактируемое состояние модуля: папки, документы с Source, ресурсы, артефакты, текущий опубликованный коммит и признак неопубликованных изменений. Только администратор платформы в пользовательской сессии.
// @ID getModuleDraft
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Success 200 {object} entities.ModuleDraftState "Черновик"
// @Header 200 {string} ETag "Ревизия черновика draft:<sequence>"
// @Failure 401 {object} shared.ErrorResponse "Требуется аутентификация"
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Failure 404 {object} shared.ErrorResponse "Модуль не найден"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/draft [get]
func (h *Handler) draft(c *fiber.Ctx) error {
	result, err := h.usecase.State(c.UserContext(), c.Params("identity"))
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	draftETag(c, result.DraftSequence)
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return c.JSON(result)
}

// @Summary Создать папку модуля
// @Description Папки модуля образуют произвольное дерево под строкой модуля и могут содержать документы разных видов. Переименование и перенос папки не меняют ссылки module:entity.
// @ID createModuleFolder
// @Tags Модули
// @Accept json
// @Param identity path string true "Идентификатор модуля"
// @Param request body FolderRequest true "Папка"
// @Success 201 {object} entities.ModuleFolder
// @Failure 400 {object} shared.ErrorResponse "Некорректная папка или родитель другого владельца"
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Failure 409 {object} shared.ErrorResponse "Имя занято или модуль в архиве"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/folders [post]
func (h *Handler) createFolder(c *fiber.Ctx) error {
	return h.saveFolder(c, 0, "")
}

// @Summary Изменить, перенести или удалить папку модуля
// @Description deleted=true удаляет папку, перенося её содержимое к родителю.
// @ID patchModuleFolder
// @Tags Модули
// @Accept json
// @Param identity path string true "Идентификатор модуля"
// @Param folder path string true "Текущий identity папки"
// @Param If-Match header string true "Ревизия папки"
// @Param request body FolderRequest true "Папка"
// @Success 200 {object} entities.ModuleFolder
// @Failure 400 {object} shared.ErrorResponse "Цикл или некорректный родитель"
// @Failure 409 {object} shared.ErrorResponse "Конфликт ревизии"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/folders/{folder} [patch]
func (h *Handler) patchFolder(c *fiber.Ctx) error {
	revision, err := shared.IfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	return h.saveFolder(c, revision, c.Params("folder"))
}

func (h *Handler) saveFolder(c *fiber.Ctx, revision int, current string) error {
	var request FolderRequest
	if err := json.Unmarshal(c.Body(), &request); err != nil {
		return respond.WriteErrorResponse(c, domainerrors.InvalidInput("invalid_json", "Request body must be a folder object"))
	}
	value := entities.ModuleFolder{ID: current, Identity: request.Identity, DisplayName: request.DisplayName, Description: request.Description, ParentIdentity: request.ParentIdentity, Meta: request.Meta}
	result, err := h.usecase.SaveFolder(c.UserContext(), c.Params("identity"), value, revision, request.Deleted)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	c.Set(fiber.HeaderETag, shared.ETag(result.Revision))
	if revision == 0 {
		return c.Status(fiber.StatusCreated).JSON(result)
	}
	return c.JSON(result)
}

// @Summary Создать документ модуля
// @Description Тело совпадает с DTO документа рабочего пространства этой коллекции (identity, displayName, source, sourceVersion, folderIdentity...). Дополнительное поле exported делает документ публичным входом module:identity. Поддерживаются types, queries, stores, updates, compositions, components, computations, converters, filters, styles, i18n-bundles, mocks, data-views.
// @ID createModuleDocument
// @Tags Модули
// @Accept json
// @Param identity path string true "Идентификатор модуля"
// @Param collection path string true "Коллекция документа" example(types)
// @Param request body object true "DTO документа и exported"
// @Success 201 {object} entities.ModuleDocument
// @Failure 400 {object} shared.ErrorResponse "Нарушен контракт документа или коллекция не поддерживается модулем"
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Failure 409 {object} shared.ErrorResponse "Имя занято внутри модуля и коллекции"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/documents/{collection} [post]
func (h *Handler) createDocument(c *fiber.Ctx) error {
	result, err := h.usecase.CreateDocument(c.UserContext(), c.Params("identity"), c.Params("collection"), append([]byte(nil), c.Body()...))
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	c.Set(fiber.HeaderETag, shared.ETag(result.Revision))
	return c.Status(fiber.StatusCreated).JSON(result)
}

// @Summary Изменить, удалить или восстановить документ модуля
// @Description Частичное изменение с проверкой ревизии документа. deleted=true/false удаляет или восстанавливает, exported меняет публичность. Черновик не влияет на подписчиков до публикации коммита.
// @ID patchModuleDocument
// @Tags Модули
// @Accept json
// @Param identity path string true "Идентификатор модуля"
// @Param collection path string true "Коллекция"
// @Param document path string true "Identity документа"
// @Param If-Match header string true "Ревизия документа"
// @Param request body object true "Изменяемые поля"
// @Success 200 {object} entities.ModuleDocument
// @Failure 400 {object} shared.ErrorResponse "Нарушен контракт документа"
// @Failure 409 {object} shared.ErrorResponse "Конфликт ревизии или имени"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/documents/{collection}/{document} [patch]
func (h *Handler) patchDocument(c *fiber.Ctx) error {
	revision, err := shared.IfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	result, err := h.usecase.PatchDocument(c.UserContext(), c.Params("identity"), c.Params("collection"), c.Params("document"), append([]byte(nil), c.Body()...), revision)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	c.Set(fiber.HeaderETag, shared.ETag(result.Revision))
	return c.JSON(result)
}

// @Summary История документа модуля
// @Description Ревизии черновика документа, включая историю, перенесённую из рабочего пространства при «Вынести в модуль».
// @ID listModuleDocumentHistory
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param collection path string true "Коллекция"
// @Param document path string true "Identity документа"
// @Success 200 {object} HistoryResponse
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Failure 404 {object} shared.ErrorResponse "Документ не найден"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/documents/{collection}/{document}/history [get]
func (h *Handler) documentHistory(c *fiber.Ctx) error {
	items, err := h.usecase.DocumentHistory(c.UserContext(), c.Params("identity"), c.Params("collection"), c.Params("document"))
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(HistoryResponse{Items: items})
}

// @Summary Создать или изменить экспортируемый ресурс
// @Description Без If-Match создаёт ресурс, с If-Match изменяет его. renderer поставляется кодовым артефактом (artifactId + entrypoint) с контрактом sfc-renderer:<Tag>. timeline-preset задаётся декларативным definition или кодовым entrypoint с контрактом timeline-preset.
// @ID saveModuleResource
// @Tags Модули
// @Accept json
// @Param identity path string true "Идентификатор модуля"
// @Param export path string true "Идентификатор экспорта"
// @Param If-Match header string false "Ревизия ресурса для изменения"
// @Param request body ResourceRequest true "Ресурс"
// @Success 200 {object} entities.ModuleResource
// @Success 201 {object} entities.ModuleResource
// @Failure 400 {object} shared.ErrorResponse "Неверный вид, контракт или артефакт"
// @Failure 409 {object} shared.ErrorResponse "Конфликт ревизии или ресурс существует"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/resources/{export} [put]
func (h *Handler) saveResource(c *fiber.Ctx) error {
	revision := 0
	if c.Get(fiber.HeaderIfMatch) != "" {
		var err error
		if revision, err = shared.IfMatch(c); err != nil {
			return respond.WriteErrorResponse(c, err)
		}
	}
	var request ResourceRequest
	if err := json.Unmarshal(c.Body(), &request); err != nil {
		return respond.WriteErrorResponse(c, domainerrors.InvalidInput("invalid_json", "Request body must be a resource object"))
	}
	value := entities.ModuleResource{ID: c.Params("export"), Kind: request.Kind, Contract: request.Contract, Label: request.Label, Description: request.Description, FolderIdentity: request.FolderIdentity, ArtifactID: request.ArtifactID, Entrypoint: request.Entrypoint, Definition: request.Definition}
	result, err := h.usecase.SaveResource(c.UserContext(), c.Params("identity"), value, revision, false)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	c.Set(fiber.HeaderETag, shared.ETag(result.Revision))
	if revision == 0 {
		return c.Status(fiber.StatusCreated).JSON(result)
	}
	return c.JSON(result)
}

// @Summary Удалить экспортируемый ресурс из черновика
// @Description Удаляет ресурс из черновика. Подписчики продолжают видеть его до публикации нового коммита.
// @ID deleteModuleResource
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param export path string true "Идентификатор экспорта"
// @Param If-Match header string true "Ревизия ресурса"
// @Success 200 {object} entities.ModuleResource
// @Failure 409 {object} shared.ErrorResponse "Конфликт ревизии"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/resources/{export} [delete]
func (h *Handler) deleteResource(c *fiber.Ctx) error {
	revision, err := shared.IfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	result, err := h.usecase.SaveResource(c.UserContext(), c.Params("identity"), entities.ModuleResource{ID: c.Params("export")}, revision, true)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(result)
}

// @Summary Загрузить кодовый артефакт
// @Description ZIP формата 3 (manifest.json без версии с exports, module.js, необязательный module.css). Одинаковые байты хранятся один раз. Только администратор платформы в пользовательской сессии; персональные токены отклоняются.
// @ID uploadModuleArtifact
// @Tags Модули
// @Accept multipart/form-data
// @Param identity path string true "Идентификатор модуля"
// @Param archive formData file true "ZIP артефакта (не более 15 МиБ)"
// @Success 200 {object} ArtifactResponse "Существующий артефакт с теми же байтами"
// @Success 201 {object} ArtifactResponse "Новый артефакт"
// @Failure 400 {object} shared.ErrorResponse "Некорректный ZIP или manifest"
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/artifacts [post]
func (h *Handler) uploadArtifact(c *fiber.Ctx) error {
	data, err := h.readUpload(c)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	result, created, err := h.usecase.UploadArtifact(c.UserContext(), c.Params("identity"), data)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	status := fiber.StatusOK
	if created {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(ArtifactResponse{ModuleArtifact: result, Created: created})
}

// @Summary Файл кодового артефакта (администратор)
// @Description Отдаёт module.js или module.css любого артефакта модуля администратору платформы, в том числе ещё не опубликованного.
// @ID getModuleArtifactAsset
// @Tags Модули
// @Produce text/javascript,text/css
// @Param identity path string true "Идентификатор модуля"
// @Param artifact path string true "ID артефакта"
// @Param file path string true "Файл" Enums(module.js,module.css)
// @Success 200 {file} file "JavaScript или CSS"
// @Failure 404 {object} shared.ErrorResponse "Файл не найден"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/artifacts/{artifact}/assets/{file} [get]
func (h *Handler) artifactAsset(c *fiber.Ctx) error {
	data, err := h.usecase.ReadArtifactAsset(c.UserContext(), c.Params("identity"), c.Params("artifact"), c.Params("file"), "")
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return SendAsset(c, c.Params("file"), data)
}

// SendAsset writes a module asset with a safe content type.
func SendAsset(c *fiber.Ctx, name string, data []byte) error {
	if name == "module.css" {
		return sendFile(c, "text/css; charset=utf-8", data)
	}
	return sendFile(c, "text/javascript; charset=utf-8", data)
}

// @Summary История публикаций модуля
// @Description Коммиты модуля от новых к старым с автором, временем, операцией (publish, restore, transfer) и отметкой текущего опубликованного состояния.
// @ID listModuleCommits
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param limit query int false "Размер страницы" default(50)
// @Param offset query int false "Смещение" default(0)
// @Success 200 {object} CommitListResponse
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/commits [get]
func (h *Handler) commits(c *fiber.Ctx) error {
	limit, offset, err := shared.LimitOffset(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	items, total, err := h.usecase.Commits(c.UserContext(), c.Params("identity"), limit, offset)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(CommitListResponse{Items: items, Total: total})
}

// @Summary Опубликовать черновик модуля
// @Description Создаёт новый текущий коммит из черновика. Все подписанные рабочие пространства увидят его при следующем GET /api/v1/domain. Повтор без изменений возвращает текущий коммит с created=false. delivered перечисляет внутренние документы (collection:identity), нужные экспортам; без поля доставляются все документы.
// @ID publishModuleCommit
// @Tags Модули
// @Accept json
// @Param identity path string true "Идентификатор модуля"
// @Param If-Match header string true "ETag черновика draft:<sequence>"
// @Param request body PublishRequest true "Сообщение и состав доставки"
// @Success 200 {object} PublishResponse "Изменений нет, текущий коммит"
// @Success 201 {object} PublishResponse "Новый коммит"
// @Failure 409 {object} shared.ErrorResponse "Черновик изменился"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/commits [post]
func (h *Handler) publishCommit(c *fiber.Ctx) error {
	expected, err := draftIfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	var request PublishRequest
	if err := json.Unmarshal(c.Body(), &request); err != nil {
		return respond.WriteErrorResponse(c, domainerrors.InvalidInput("invalid_json", "Request body must contain message"))
	}
	result, created, err := h.usecase.PublishCommit(c.UserContext(), c.Params("identity"), expected, request.Message, request.Delivered)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	status := fiber.StatusOK
	if created {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(PublishResponse{ModuleCommit: result, Created: created})
}

// @Summary Изменения коммита модуля
// @Description Список изменённых документов, ресурсов и папок с состоянием до и после относительно родителя или коммита against.
// @ID diffModuleCommit
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param commit path string true "ID коммита"
// @Param against query string false "ID коммита для сравнения (по умолчанию родитель)"
// @Success 200 {object} entities.ModuleCommitDiff
// @Failure 404 {object} shared.ErrorResponse "Коммит не найден"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/commits/{commit}/diff [get]
func (h *Handler) commitDiff(c *fiber.Ctx) error {
	result, err := h.usecase.CommitDiff(c.UserContext(), c.Params("identity"), c.Params("commit"), c.Query("against"))
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(result)
}

// @Summary Восстановить содержимое коммита модуля
// @Description Публикует содержимое выбранного коммита новым текущим коммитом и приводит черновик к нему. Рабочие пространства и их коммиты не меняются.
// @ID restoreModuleCommit
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param commit path string true "ID коммита"
// @Param If-Match header string true "ETag черновика draft:<sequence>"
// @Success 201 {object} entities.ModuleCommit
// @Failure 409 {object} shared.ErrorResponse "Черновик изменился"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/commits/{commit}/restore [post]
func (h *Handler) restoreCommit(c *fiber.Ctx) error {
	expected, err := draftIfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	result, err := h.usecase.RestoreCommit(c.UserContext(), c.Params("identity"), c.Params("commit"), expected)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.Status(fiber.StatusCreated).JSON(result)
}

// @Summary Где используется модуль
// @Description Подключения и сохранённые ссылки module:entity в доступных запросившему рабочих пространствах. Недоступные рабочие пространства не учитываются и не раскрываются. Подключение без ссылок не является использованием (references пуст).
// @ID getModuleUsage
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param workspace query string false "Фильтр по рабочему пространству"
// @Param target query string false "Фильтр по ресурсу или документу module:entity"
// @Param limit query int false "Размер страницы" default(50)
// @Param offset query int false "Смещение" default(0)
// @Success 200 {object} UsageResponse
// @Failure 404 {object} shared.ErrorResponse "Модуль не найден"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/usage [get]
func (h *Handler) usage(c *fiber.Ctx) error {
	limit, offset, err := shared.LimitOffset(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	page, err := h.usecase.Usage(c.UserContext(), c.Params("identity"), catalog.UsageQuery{Workspace: c.Query("workspace"), Target: c.Query("target"), Limit: limit, Offset: offset})
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(UsageResponse(page))
}
