package modules

import "github.com/gofiber/fiber/v2"

func RegisterRoutes(router fiber.Router, h *Handler) {
	group := router.Group("/modules")
	group.Get("", h.list)
	group.Post("", h.create)
	group.Get("/:identity", h.detail)
	group.Patch("/:identity", h.patch)
	group.Delete("/:identity", h.softDelete)
	group.Post("/:identity/restore", h.restore)
	group.Post("/:identity/versions", h.publish)
	group.Get("/:identity/versions/:version", h.version)
	group.Get("/:identity/versions/:version/archive", h.archive)
	group.Get("/:identity/versions/:version/assets/:file", h.asset)
	group.Get("/:identity/state", h.state)
	group.Post("/:identity/folders", h.createFolder)
	group.Patch("/:identity/folders/:folder", h.patchFolder)
	group.Post("/:identity/documents/:collection", h.createDocument)
	group.Patch("/:identity/documents/:collection/:document", h.patchDocument)
	group.Get("/:identity/documents/:collection/:document/history", h.documentHistory)
	group.Put("/:identity/resources/:export", h.saveResource)
	group.Delete("/:identity/resources/:export", h.deleteResource)
	group.Post("/:identity/artifacts", h.uploadArtifact)
	group.Get("/:identity/artifacts/:artifact/assets/:file", h.artifactAsset)
	group.Get("/:identity/commits", h.commits)
	group.Post("/:identity/commits", h.createCommit)
	group.Get("/:identity/commits/:commit/diff", h.commitDiff)
	group.Post("/:identity/commits/:commit/restore", h.restoreCommit)
	group.Get("/:identity/revisions", h.revisions)
	group.Post("/:identity/revisions/:revision/restore", h.restoreRevision)
	group.Get("/:identity/usage", h.usage)
}
