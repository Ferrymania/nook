package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/service"
)

// This cookie identifies a browser for display across logins. Account
// ownership always comes from the authenticated request.
const browserDeviceCookie = "nook_browser_device"

func browserDeviceID(c *gin.Context) string {
	value, _ := c.Cookie(browserDeviceCookie)
	if id, err := uuid.Parse(value); err == nil && id != uuid.Nil {
		return "browser:" + id.String()
	}
	return ""
}

func rememberBrowserDevice(c *gin.Context, svc *service.Container, userID string) string {
	if svc.Device == nil || userID == "" {
		return ""
	}
	deviceID := browserDeviceID(c)
	if deviceID == "" {
		if !strings.HasPrefix(c.Request.UserAgent(), "Mozilla/") {
			return ""
		}
		id := uuid.NewString()
		http.SetCookie(c.Writer, &http.Cookie{
			Name: browserDeviceCookie, Value: id, Path: "/api",
			MaxAge: 365 * 24 * 60 * 60, HttpOnly: true,
			Secure: requestIsHTTPS(c), SameSite: http.SameSiteLaxMode,
		})
		deviceID = "browser:" + id
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 750*time.Millisecond)
	defer cancel()
	if err := svc.Device.RecordBrowser(ctx, userID, deviceID, browserDeviceName(c.Request.UserAgent()), c.ClientIP()); err != nil && svc.Log != nil {
		svc.Log.Debug("record browser device", zap.Error(err))
	}
	return deviceID
}

func browserDeviceName(ua string) string {
	browser := "浏览器"
	for _, match := range []struct{ token, name string }{
		{"Edg", "Edge"},
		{"OPR/", "Opera"},
		{"SamsungBrowser/", "Samsung Internet"},
		{"FxiOS/", "Firefox"},
		{"Firefox/", "Firefox"},
		{"CriOS/", "Chrome"},
		{"Chrome/", "Chrome"},
		{"Safari/", "Safari"},
	} {
		if strings.Contains(ua, match.token) {
			browser = match.name
			break
		}
	}
	if platform := embyDeviceFromUserAgent(ua); platform != "" {
		return browser + " · " + platform
	}
	return browser
}
