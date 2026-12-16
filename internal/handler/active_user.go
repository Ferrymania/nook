package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service"
)

const embyCtxUserName = "emby_user_name"

func denyWebAccess(c *gin.Context) {
	clearAccessTokenCookie(c)
	message := service.ErrWebAccessDisabled.Error()
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 40306, "message": message, "error": message})
}

func activeUserRequired(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid, _ := c.Get(middleware.CtxUserID)
		userID, _ := uid.(string)
		if userID == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": 40101, "message": "missing user"})
			return
		}
		if svc == nil || svc.Repo == nil || svc.Repo.User == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"code": 50301, "message": "unable to verify account state"})
			return
		}
		u, err := svc.Repo.User.FindByID(c.Request.Context(), userID)
		if err != nil {
			// A missing user is returned as (nil, nil). Query failures must not be
			// treated as rejected credentials and trigger a browser token refresh.
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"code": 50301, "message": "unable to verify account state"})
			return
		}
		if u == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": 40101, "message": "user not found"})
			return
		}
		if !matchesSessionVersion(c, u) {
			clearAccessTokenCookie(c)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": 40101, "message": "请重新登录"})
			return
		}
		if !u.IsActive {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 40302, "message": "user account is disabled"})
			return
		}
		if u.ExpiredAt != nil && time.Now().After(*u.ExpiredAt) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 40303, "message": "user account has expired"})
			return
		}
		if !u.AllowsWebAccess() && c.GetString(middleware.CtxTokenPurpose) != model.EmbyTokenPurpose {
			denyWebAccess(c)
			return
		}
		if u.ForcePasswordReset && !middleware.PasswordResetRequestAllowed(c) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 40305, "message": service.ErrPasswordResetRequired.Error()})
			return
		}
		if !u.ForcePasswordReset && c.GetString(middleware.CtxTokenPurpose) == service.PasswordResetTokenPurpose {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": 40101, "message": "password changed; sign in again"})
			return
		}
		if !validDeviceSession(c, svc, userID) {
			return
		}
		settings := u.DecodePlaybackSettings()
		c.Request = c.Request.WithContext(service.WithContentRatingPolicy(c.Request.Context(), model.ContentRatingPolicy{MaxContentRatingLevel: model.ContentRatingLevel(settings.ContentRatingLimit, "US"), HideUnrated: settings.HideUnrated}))
		c.Next()
	}
}

func activeEmbyUserRequired(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid, _ := c.Get(middleware.CtxUserID)
		userID, _ := uid.(string)
		u, err := svc.Repo.User.FindByID(c.Request.Context(), userID)
		if userID == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"Code": 40101, "Message": "User not found"})
			return
		}
		if err != nil {
			if service.IsTransientDatabaseLock(err) {
				c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"Code": 50301, "Message": "Unable to verify account state"})
				return
			}
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"Code": 40101, "Message": "User not found"})
			return
		}
		if u == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"Code": 40101, "Message": "User not found"})
			return
		}
		if !matchesSessionVersion(c, u) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"Code": 40101, "Message": "Session revoked; sign in again"})
			return
		}
		if !u.IsActive {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"Code": 40302, "Message": "User account is disabled"})
			return
		}
		if u.ExpiredAt != nil && time.Now().After(*u.ExpiredAt) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"Code": 40303, "Message": "User account has expired"})
			return
		}
		if u.ForcePasswordReset {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"Code": 40305, "Message": service.ErrPasswordResetRequired.Error()})
			return
		}
		c.Set(embyCtxUserName, u.Username)
		if !validDeviceSession(c, svc, userID) {
			return
		}
		settings := u.DecodePlaybackSettings()
		c.Request = c.Request.WithContext(service.WithContentRatingPolicy(c.Request.Context(), model.ContentRatingPolicy{MaxContentRatingLevel: model.ContentRatingLevel(settings.ContentRatingLimit, "US"), HideUnrated: settings.HideUnrated}))
		c.Next()
	}
}

func matchesSessionVersion(c *gin.Context, u *model.User) bool {
	return c.GetInt64(middleware.CtxSessionVersion) == u.SessionVersion
}

func validDeviceSession(c *gin.Context, svc *service.Container, userID string) bool {
	id := c.GetString(middleware.CtxDeviceSessionID)
	legacyID := ""
	purpose := c.GetString(middleware.CtxTokenPurpose)
	if id == "" && svc.Device != nil && (purpose == "" || purpose == model.EmbyTokenPurpose) {
		legacyID = browserDeviceID(c)
		if isEmbyPlayback(c) {
			legacyID = embyClientInfoFromRequest(c).DeviceID
		}
	}
	id, ok, err := svc.Repo.UserDevice.ResolveSession(c.Request.Context(), userID, id, legacyID)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"code": 50301, "message": "暂时无法验证登录设备"})
		return false
	}
	if !ok {
		if isEmbyPlayback(c) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"Code": 40101, "Message": "设备已下线，请重新登录"})
		} else {
			clearAccessTokenCookie(c)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": 40101, "message": "设备已下线，请重新登录"})
		}
		return false
	}
	if id != "" {
		c.Set(middleware.CtxDeviceSessionID, id)
	}
	return true
}
