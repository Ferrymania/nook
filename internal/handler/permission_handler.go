// Package handler — 权限相关 HTTP Handler。
package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/service"
)

// PermissionHandler 权限相关 HTTP 处理。
type PermissionHandler struct {
	svc *service.Container
	log *zap.Logger
}

// NewPermissionHandler 创建权限处理器。
func NewPermissionHandler(svc *service.Container, log *zap.Logger) *PermissionHandler {
	return &PermissionHandler{svc: svc, log: log}
}

// GetMyPermissions 获取当前用户的权限。
// GET /api/auth/permissions
func (h *PermissionHandler) GetMyPermissions(c *gin.Context) {
	currentUserID := middleware.GetUserID(c)
	if currentUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"code": 40101, "message": "authentication required", "data": nil})
		return
	}

	perms, err := h.svc.Permissions.Effective(c.Request.Context(), currentUserID)
	if err != nil {
		if service.IsTransientDatabaseLock(err) {
			role := middleware.GetUserRole(c)
			tier := middleware.GetUserTier(c)
			c.JSON(http.StatusOK, gin.H{
				"code":    0,
				"message": "ok",
				"data": gin.H{
					"permissions": service.FallbackPermissions(currentUserID, role),
					"role":        role,
					"tier":        tier,
					"is_super":    role == "admin" || tier == "plus",
				},
			})
			return
		}
		h.log.Error("get my permissions failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"code": 50001, "message": "internal error", "data": nil})
		return
	}

	// 同时返回角色和等级信息
	role := middleware.GetUserRole(c)
	tier := middleware.GetUserTier(c)

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "ok",
		"data": gin.H{
			"permissions": perms,
			"role":        role,
			"tier":        tier,
			"is_super":    role == "admin" || tier == "plus",
		},
	})
}
