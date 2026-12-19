package workspace_module

import "github.com/gofiber/fiber/v2"

// RegisterRoutes registers workspace-scoped shared module routes (X-Endge-Workspace).
func RegisterRoutes(router fiber.Router, h *Handler) {
	group := router.Group("/workspace-modules")
	group.Get("", h.list)
	group.Put("/:identity", h.connect)
	group.Delete("/:identity", h.disconnect)
	group.Get("/:identity/usage", h.usage)
	group.Get("/:identity/artifacts/:artifact/assets/:file", h.asset)
	group.Post("/:identity/transfers/plan", h.planTransfer)
	group.Post("/:identity/transfers", h.transfer)
}
