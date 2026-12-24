// Package handler — per-user feature toggle endpoints.
//
//	GET /auth/permissions          → caller's effective permissions
//	GET /admin/users/:id/permissions
//	PUT /admin/users/:id/permissions
//	POST /admin/users/:id/permissions/reset
package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service"
)

func getMyPermissionsHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := middleware.GetUserID(c)
		if userID == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"code": 40101, "message": "authentication required", "data": nil})
			return
		}
		role, tier := middleware.GetUserRole(c), middleware.GetUserTier(c)
		perms, err := svc.Permissions.Effective(c.Request.Context(), userID)
		if err != nil {
			if !service.IsTransientDatabaseLock(err) {
				svc.Log.Error("get my permissions failed", zap.Error(err))
				c.JSON(http.StatusInternalServerError, gin.H{"code": 50001, "message": "internal error", "data": nil})
				return
			}
			perms = service.PermissionsForRole(userID, role)
		}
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
}

func requirePermission(svc *service.Container, key string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if middleware.IsAdmin(c) {
			c.Next()
			return
		}
		userID := middleware.GetUserID(c)
		if userID == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		row, err := svc.Permissions.Effective(c.Request.Context(), userID)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if row == nil || !row.PermissionMap()[key] {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "permission denied"})
			return
		}
		c.Next()
	}
}

func getUserPermissionsHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		row, err := svc.Permissions.Effective(c.Request.Context(), c.Param("id"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if row == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		c.JSON(http.StatusOK, row)
	}
}

func updateUserPermissionsHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		var p model.UserPermission
		if err := c.ShouldBindJSON(&p); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := svc.Permissions.Save(c.Request.Context(), c.Param("id"), &p); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, p)
	}
}

func resetUserPermissionsHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		row, err := svc.Permissions.Reset(c.Request.Context(), c.Param("id"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, row)
	}
}
