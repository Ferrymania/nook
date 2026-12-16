package handler

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service"
)

func playbackClient(c *gin.Context) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(c.ClientIP()+"\x00"+c.Request.UserAgent())))
}

func isEmbyPlayback(c *gin.Context) bool {
	return c.GetString(middleware.EmbyCtxUserID) != "" || c.GetString(middleware.CtxTokenPurpose) == model.EmbyTokenPurpose ||
		(c.Query("api_key") != "" && c.Query("DeviceId") != "" && c.GetString(middleware.CtxTokenPurpose) == "")
}

func playbackIdentity(c *gin.Context, mediaID, playerID string) service.PlaybackRequest {
	r := service.PlaybackRequest{
		PlaybackTerminal: service.PlaybackTerminal{UserID: c.GetString(middleware.CtxUserID)},
		MediaID:          mediaID,
	}
	purpose := c.GetString(middleware.CtxTokenPurpose)
	switch {
	case isEmbyPlayback(c):
		device := embyClientInfoFromRequest(c).DeviceID
		if device == "" {
			device = "client:" + playbackClient(c)
		}
		r.DeviceID = "emby:" + device
		r.SessionID = firstQueryValue(c, "PlaySessionId", "playSessionId")
	case purpose == service.ExternalPlaybackTokenPurpose:
		r.DeviceID = "external:" + playbackClient(c)
	default:
		browser := browserDeviceID(c)
		if browser == "" {
			browser = playbackClient(c)
		}
		r.DeviceID = "web:" + browser + ":" + playerID
	}
	return r
}

// Emby clients may follow a DirectStreamUrl without sending the device headers
// again. Keep the identity on Nook's own URLs, never on third-party links.
func embyPlaybackURL(raw, device, session string) string {
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/") {
		return raw
	}
	q := u.Query()
	if device != "" {
		q.Set("DeviceId", device)
	}
	if session != "" {
		q.Set("PlaySessionId", session)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func checkPlayback(c *gin.Context, svc *service.Container, mediaID string, checkOnly bool) (func(bool), bool) {
	limits := svc.Sessions.PlaybackLimits()
	if !limits.Enabled() {
		return nil, true
	}
	r := playbackIdentity(c, mediaID, c.Query("player_id"))
	return admitPlayback(c, svc, r, checkOnly)
}

func admitPlayback(c *gin.Context, svc *service.Container, r service.PlaybackRequest, checkOnly bool) (func(bool), bool) {
	finish, err := svc.Sessions.AdmitPlayback(r, checkOnly || c.Request.Method == http.MethodHead)
	if err != nil {
		c.Header("Cache-Control", "no-store")
		if isEmbyPlayback(c) {
			embyError(c, http.StatusTooManyRequests, err.Error())
		} else {
			c.JSON(http.StatusTooManyRequests, gin.H{"code": "playback_limit", "error": err.Error(), "message": err.Error()})
		}
		return nil, false
	}
	return finish, true
}

func finishPlayback(c *gin.Context, finish func(bool)) {
	if finish != nil {
		status := c.Writer.Status()
		finish(c.Writer.Written() && (status == http.StatusOK || status == http.StatusPartialContent || status == http.StatusFound))
	}
}
