package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/service"
)

func embySessionsHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		if svc.Sessions == nil {
			c.JSON(http.StatusOK, []any{})
			return
		}
		out := make([]gin.H, 0)
		ctx := service.WithPlaybackPolicyCache(c.Request.Context())
		for _, sess := range svc.Sessions.List(ctx) {
			last := sess.LastActivityAt
			itemID := sess.ItemID
			playState := gin.H{
				"PositionTicks": sess.PositionTicks,
				"IsPaused":      sess.IsPaused,
				"PlayMethod":    "DirectStream",
				"CanSeek":       true,
			}
			row := gin.H{
				"Id":                    sess.ID,
				"ServerId":              "nook-001",
				"Client":                sess.Client,
				"DeviceId":              sess.DeviceID,
				"DeviceName":            sess.DeviceName,
				"UserId":                sess.UserID,
				"UserName":              sess.UserName,
				"LastActivityDate":      last,
				"RemoteEndPoint":        sess.RemoteEndPoint,
				"PlayState":             playState,
				"SupportsRemoteControl": true,
			}
			if itemID != "" && sess.IsPlaying {
				nowPlaying := gin.H{"Id": itemID}
				if svc.Emby != nil {
					if item, _ := svc.Emby.Item(ctx, itemID, sess.UserID); item != nil {
						for _, key := range []string{"Name", "Type", "RunTimeTicks", "PrimaryImageItemId", "ImageTags", "SeriesName", "SeasonName", "IndexNumber", "ParentIndexNumber"} {
							if val, ok := item[key]; ok && val != nil {
								nowPlaying[key] = val
							}
						}
					}
				}
				row["NowPlayingItem"] = nowPlaying
			}
			out = append(out, row)
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, out)
	}
}

func embySessionLogoutHandler(svc *service.Container, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid, _ := embyPublicSessionIdentity(c, svc, jwtSecret)
		if uid != "" {
			clientInfo := embyClientInfoFromRequest(c)
			if svc.Device != nil {
				if err := svc.Device.LogoutSession(c.Request.Context(), uid, c.GetString(middleware.CtxDeviceSessionID), clientInfo.DeviceID); err != nil {
					embyError(c, http.StatusServiceUnavailable, "设备下线失败，请重试")
					return
				}
			} else if svc.Sessions != nil {
				svc.Sessions.Logout(c.Request.Context(), uid, clientInfo.DeviceID, c.ClientIP())
			}
		}
		c.Status(http.StatusNoContent)
	}
}

func embySessionCapabilitiesHandler(svc *service.Container, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		recordEmbyPublicSessionActivity(c, svc, jwtSecret)
		c.Status(http.StatusNoContent)
	}
}

func recordEmbyPublicSessionActivity(c *gin.Context, svc *service.Container, jwtSecret string) {
	uid, username := embyPublicSessionIdentity(c, svc, jwtSecret)
	recordEmbySessionActivity(c, svc, uid, username)
}

func embyPublicSessionIdentity(c *gin.Context, svc *service.Container, jwtSecret string) (string, string) {
	if uid := embyUserID(c); uid != "" {
		return uid, embyContextUserName(c)
	}
	token := embyRequestToken(c)
	if strings.TrimSpace(token) == "" || strings.TrimSpace(jwtSecret) == "" {
		return "", ""
	}
	claims := &middleware.Claims{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrTokenSignatureInvalid
		}
		return []byte(jwtSecret), nil
	})
	if err != nil || !parsed.Valid {
		return "", ""
	}
	if !claims.AllowsEmbyAPI() {
		return "", ""
	}
	uid := strings.TrimSpace(claims.UserID)
	if uid == "" {
		return "", ""
	}
	if svc != nil && svc.Repo != nil && svc.Repo.User != nil {
		user, err := svc.Repo.User.FindByID(c.Request.Context(), uid)
		if err != nil || user == nil || user.SessionVersion != claims.SessionVersion {
			return "", ""
		}
		legacyID := ""
		if svc.Device != nil && claims.DeviceSessionID == "" {
			legacyID = embyClientInfoFromRequest(c).DeviceID
		}
		id, valid, err := svc.Repo.UserDevice.ResolveSession(c.Request.Context(), uid, claims.DeviceSessionID, legacyID)
		if err != nil || !valid {
			return "", ""
		}
		c.Set(middleware.CtxDeviceSessionID, id)
		return uid, user.Username
	}
	return uid, ""
}
