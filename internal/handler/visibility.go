package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service"
)

func mediaVisibilityForRequest(c *gin.Context, svc *service.Container) service.MediaVisibility {
	return service.UserDefaultMediaVisibility(c.Request.Context(), svc.Repo, currentUserID(c))
}

func mediaVisibleForRequest(c *gin.Context, svc *service.Container, media *model.Media) bool {
	return mediaVisibilityForRequest(c, svc).Allows(media)
}

func currentUserID(c *gin.Context) string {
	uid, _ := c.Get(middleware.CtxUserID)
	return toString(uid)
}
