package handler

import (
	"errors"
	"net/http"

	"github.com/Ferrymania/nook/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func registerEmbyCollectionRoutes(auth *gin.RouterGroup, svc *service.Container) {
	create := func(c *gin.Context) {
		if !embyCollectionWriteAllowed(c) {
			return
		}
		name := firstQueryValue(c, "Name", "name")
		if name == "" {
			name = c.PostForm("Name")
		}
		out, err := svc.Emby.CreateCollection(c.Request.Context(), embyEffectiveUserID(c), name, playlistQueryIDs(c, "Ids"))
		if err != nil {
			embyCollectionError(c, err)
			return
		}
		c.JSON(http.StatusOK, out)
	}
	change := func(remove bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			if !embyCollectionWriteAllowed(c) {
				return
			}
			err := svc.Emby.ChangeCollectionMembers(c.Request.Context(), embyEffectiveUserID(c), c.Param("id"), playlistQueryIDs(c, "Ids"), remove)
			if err != nil {
				embyCollectionError(c, err)
				return
			}
			c.Status(http.StatusOK)
		}
	}
	for _, path := range []struct{ root, items, remove string }{
		{"/Collections", "/Items", "/Delete"},
		{"/collections", "/items", "/delete"},
	} {
		auth.POST(path.root, create)
		items := path.root + "/:id" + path.items
		auth.POST(items, change(false))
		auth.DELETE(items, change(true))
		auth.POST(items+path.remove, change(true))
	}
}

// Collection editing requires a signed session. The compatibility-only
// identity used by some playback clients does not grant management access.
func embyCollectionWriteAllowed(c *gin.Context) bool {
	if userIdDirectToken(c) != "" {
		embyError(c, http.StatusUnauthorized, "sign in to manage collections")
		return false
	}
	return true
}

func embyCollectionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrCollectionForbidden):
		embyError(c, http.StatusForbidden, err.Error())
	case errors.Is(err, service.ErrCollectionInvalid):
		embyError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		embyError(c, http.StatusNotFound, "collection or movie not found")
	default:
		embyError(c, http.StatusInternalServerError, "could not update collection")
	}
}
