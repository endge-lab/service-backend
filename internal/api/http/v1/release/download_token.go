package release

import (
	"time"

	"github.com/endge-lab/service-backend/internal/api/http/respond"
	"github.com/endge-lab/service-backend/internal/api/http/v1/shared"
	"github.com/gofiber/fiber/v2"
)

// DownloadTokenResponse contains the current credential or the expiry of a legacy link.
type DownloadTokenResponse struct {
	Token     string     `json:"token,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// @Summary Получить действующую ссылку скачивания Bundle
// @Description Требует Workspace Admin. Возвращает токен бессрочной ссылки, срок старой ссылки или пустой объект, если активной ссылки нет.
// @ID getReleaseDownloadToken
// @Tags Релизы
// @Produce json
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Identity релиза"
// @Success 200 {object} DownloadTokenResponse
// @Failure 401 {object} shared.ErrorResponse
// @Failure 403 {object} shared.ErrorResponse
// @Failure 404 {object} shared.ErrorResponse
// @Security BearerAuth
// @Router /api/v1/releases/{identity}/download-token [get]
func (h *Handler) GetDownloadToken(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	identity, err := shared.PathParam(c, "identity")
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	link, err := h.usecase.GetDownloadToken(c.UserContext(), identity)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	return c.JSON(DownloadTokenResponse{Token: link.Token, ExpiresAt: link.ExpiresAt})
}

// @Summary Выпустить ссылку скачивания Bundle
// @Description Требует Workspace Admin. Выпуск заменяет текущий токен релиза. Ссылка действует до явного отзыва или повторного выпуска.
// @ID issueReleaseDownloadToken
// @Tags Релизы
// @Produce json
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Identity релиза"
// @Success 201 {object} DownloadTokenResponse
// @Failure 401 {object} shared.ErrorResponse
// @Failure 403 {object} shared.ErrorResponse
// @Failure 404 {object} shared.ErrorResponse
// @Security BearerAuth
// @Router /api/v1/releases/{identity}/download-token [post]
func (h *Handler) IssueDownloadToken(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	identity, err := shared.PathParam(c, "identity")
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	link, err := h.usecase.IssueDownloadToken(c.UserContext(), identity)
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(DownloadTokenResponse{Token: link.Token})
}

// @Summary Отозвать ссылку скачивания Bundle
// @Description Требует Workspace Admin. Отзывает текущий токен скачивания указанного релиза. Повторный отзыв возвращает 204.
// @ID revokeReleaseDownloadToken
// @Tags Релизы
// @Param X-Endge-Workspace header string true "Identity рабочего пространства"
// @Param identity path string true "Identity релиза"
// @Success 204
// @Failure 401 {object} shared.ErrorResponse
// @Failure 403 {object} shared.ErrorResponse
// @Failure 404 {object} shared.ErrorResponse
// @Security BearerAuth
// @Router /api/v1/releases/{identity}/download-token [delete]
func (h *Handler) RevokeDownloadToken(c *fiber.Ctx) error {
	identity, err := shared.PathParam(c, "identity")
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	if err := h.usecase.RevokeDownloadToken(c.UserContext(), identity); err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// DownloadByToken intercepts the Bundle route only when the caller supplied a download credential.
func (h *Handler) DownloadByToken(c *fiber.Ctx) error {
	tokens := c.Context().QueryArgs().PeekMulti("token")
	if len(tokens) == 0 {
		return c.Next()
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	c.Set("Referrer-Policy", "no-referrer")
	if len(tokens) != 1 {
		return respond.WriteErrorResponse(c, respond.ErrValidationError)
	}
	identity, err := shared.PathParam(c, "identity")
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	data, err := h.usecase.GetBuildByDownloadToken(c.UserContext(), identity, string(tokens[0]))
	if err != nil {
		return respond.WriteErrorResponse(c, err)
	}
	c.Set(fiber.HeaderContentType, "application/gzip")
	c.Attachment(shared.SafeAttachmentName(identity, "release") + ".endge-bundle.gz")
	return c.Send(data)
}
