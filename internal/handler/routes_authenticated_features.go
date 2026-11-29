package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Ferrymania/nook/internal/service"
)

func registerAuthedRealtimeRoutes(authed *gin.RouterGroup, svc *service.Container) {
	authed.GET("/ws", wsHandler(svc))
}
