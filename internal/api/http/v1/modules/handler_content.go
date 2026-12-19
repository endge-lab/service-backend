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

// @Summary Текущее состояние общего модуля
// @Description Живое состояние модуля: папки, документы с Source (включая внутренние), ресурсы, артефакты, последний коммит и признак изменений после него. Это же состояние сразу получают подписанные рабочие пространства (только доставляемые документы). Только администратор платформы в пользовательской сессии.
// @ID getModuleState
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Success 200 {object} entities.ModuleState "Текущее состояние"
// @Header 200 {string} ETag "Счётчик изменений модуля module:<changeSequence>"
// @Failure 401 {object} shared.ErrorResponse "Требуется аутентификация"
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Failure 404 {object} shared.ErrorResponse "Модуль не найден"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/state [get]
func (h *Handler) state(c *fiber.Ctx) error {
	result, err := h.usecase.State(c.UserContext(), c.Params("identity"))
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	sequenceETag(c, result.ChangeSequence)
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
// @Description Частичное изменение с проверкой ревизии документа. deleted=true/false удаляет или восстанавливает, exported меняет публичность. Изменение сразу видно подписанным рабочим пространствам и записывается ревизией в историю модуля.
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
// @Description Ревизии документа модуля от новых к старым, включая историю, перенесённую из рабочего пространства при «Вынести в модуль».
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

// @Summary Удалить экспортируемый ресурс модуля
// @Description Удаляет ресурс из текущего состояния модуля. Удаление записывается ревизией и откатывается восстановлением ревизии или коммита.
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
// @Description Отдаёт module.js или module.css любого артефакта модуля администратору платформы, в том числе не используемого ресурсами.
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

// @Summary Коммиты модуля
// @Description Коммиты модуля от новых к старым с автором, временем, операцией (commit, restore, transfer) и отметкой последнего коммита. Коммит — точка в истории, а не шаг доставки: подписчики всегда видят текущее состояние.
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

// @Summary Зафиксировать коммит модуля
// @Description Создаёт коммит — именованную точку истории с полным снимком текущего состояния. На подписчиков не влияет: они уже видят текущее состояние. Повтор без изменений после последнего коммита возвращает его с created=false.
// @ID createModuleCommit
// @Tags Модули
// @Accept json
// @Param identity path string true "Идентификатор модуля"
// @Param If-Match header string true "ETag модуля module:<changeSequence>"
// @Param request body CommitRequest true "Сообщение коммита"
// @Success 200 {object} CommitResponse "Изменений нет, последний коммит"
// @Success 201 {object} CommitResponse "Новый коммит"
// @Failure 409 {object} shared.ErrorResponse "Модуль изменился"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/commits [post]
func (h *Handler) createCommit(c *fiber.Ctx) error {
	expected, err := sequenceIfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	var request CommitRequest
	if err := json.Unmarshal(c.Body(), &request); err != nil {
		return respond.WriteErrorResponse(c, domainerrors.InvalidInput("invalid_json", "Request body must contain message"))
	}
	result, created, err := h.usecase.Commit(c.UserContext(), c.Params("identity"), expected, request.Message)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	status := fiber.StatusOK
	if created {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(CommitResponse{ModuleCommit: result, Created: created})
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
// @Description Возвращает модуль к содержимому выбранного коммита: изменения записываются ревизиями, подписчики сразу видят восстановленное состояние, создаётся коммит restore. Ничего не теряется — восстановление можно отменить. Рабочие пространства и их коммиты не меняются.
// @ID restoreModuleCommit
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param commit path string true "ID коммита"
// @Param If-Match header string true "ETag модуля module:<changeSequence>"
// @Success 201 {object} entities.ModuleCommit
// @Failure 409 {object} shared.ErrorResponse "Модуль изменился"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/commits/{commit}/restore [post]
func (h *Handler) restoreCommit(c *fiber.Ctx) error {
	expected, err := sequenceIfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	result, err := h.usecase.RestoreCommit(c.UserContext(), c.Params("identity"), c.Params("commit"), expected)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.Status(fiber.StatusCreated).JSON(result)
}

// @Summary История изменений модуля
// @Description Ревизии документов, папок и ресурсов модуля от новых к старым. committed=false — изменения после последнего коммита. after/upTo выбирают изменения одного коммита по changeSequence.
// @ID listModuleRevisions
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param kind query string false "document, folder или resource"
// @Param type query string false "Коллекция документа"
// @Param entity query string false "ID сущности"
// @Param after query int false "Только changeSequence больше значения"
// @Param upTo query int false "Только changeSequence не больше значения"
// @Param limit query int false "Размер страницы" default(50)
// @Param offset query int false "Смещение" default(0)
// @Success 200 {object} RevisionListResponse
// @Failure 403 {object} shared.ErrorResponse "Требуется администратор платформы"
// @Failure 404 {object} shared.ErrorResponse "Модуль не найден"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/revisions [get]
func (h *Handler) revisions(c *fiber.Ctx) error {
	limit, offset, err := shared.LimitOffset(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	filter := entities.ModuleRevisionFilter{Kind: c.Query("kind"), Type: c.Query("type"), EntityID: c.Query("entity"), Limit: limit, Offset: offset}
	filter.AfterSequence = int64(c.QueryInt("after", 0))
	filter.UpToSequence = int64(c.QueryInt("upTo", 0))
	items, total, err := h.usecase.Revisions(c.UserContext(), c.Params("identity"), filter)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.JSON(RevisionListResponse{Items: items, Total: total})
}

// @Summary Восстановить ревизию модуля
// @Description Возвращает документ, папку или ресурс к состоянию выбранной ревизии, в том числе удалённую сущность. Восстановление записывается новой ревизией и сразу видно подписчикам.
// @ID restoreModuleRevision
// @Tags Модули
// @Param identity path string true "Идентификатор модуля"
// @Param revision path string true "ID ревизии"
// @Param If-Match header string true "ETag модуля module:<changeSequence>"
// @Success 201 {object} RevisionRestoreResponse
// @Failure 409 {object} shared.ErrorResponse "Модуль изменился или имя занято"
// @Failure 428 {object} shared.ErrorResponse "Требуется If-Match"
// @Security BearerAuth
// @Router /api/v1/modules/{identity}/revisions/{revision}/restore [post]
func (h *Handler) restoreRevision(c *fiber.Ctx) error {
	expected, err := sequenceIfMatch(c)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	result, err := h.usecase.RestoreRevision(c.UserContext(), c.Params("identity"), c.Params("revision"), expected)
	if err != nil {
		return respond.RespondDomainError(c, nil, err)
	}
	return c.Status(fiber.StatusCreated).JSON(RevisionRestoreResponse{Revision: result})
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
