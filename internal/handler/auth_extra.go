package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/service"
)

// logoutHandler clears the web access-token cookie.
func logoutHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		if svc.Device != nil {
			if err := svc.Device.LogoutSession(c.Request.Context(), sessionUserID(c), c.GetString(middleware.CtxDeviceSessionID), browserDeviceID(c)); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "设备下线失败，请重试"})
				return
			}
		}
		clearAccessTokenCookie(c)
		c.Status(http.StatusNoContent)
	}
}
