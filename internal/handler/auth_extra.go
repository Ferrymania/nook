package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Ferrymania/nook/internal/service"
)

// logoutHandler clears the web access-token cookie.
func logoutHandler(_ *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		clearAccessTokenCookie(c)
		c.Status(http.StatusNoContent)
	}
}
