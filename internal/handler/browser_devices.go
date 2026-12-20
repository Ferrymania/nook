package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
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

func browserLoginDevice(c *gin.Context) model.UserDevice {
	id := browserDeviceID(c)
	if id == "" {
		id = "browser:" + uuid.NewString()
	}
	return model.UserDevice{DeviceID: id, DeviceName: browserDeviceName(c.Request.UserAgent()), Client: service.BrowserClientName, LastIP: c.ClientIP(), Browser: true}
}

func setBrowserDeviceCookie(c *gin.Context, deviceID string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: browserDeviceCookie, Value: strings.TrimPrefix(deviceID, "browser:"), Path: "/api",
		MaxAge: 365 * 24 * 60 * 60, HttpOnly: true,
		Secure: requestIsHTTPS(c), SameSite: http.SameSiteLaxMode,
	})
}

func rememberBrowserDevice(c *gin.Context, svc *service.Container, userID string) string {
	if id := c.GetString(middleware.CtxDeviceSessionID); id != "" {
		return id
	}
	// Legacy web credentials may predate browser registration.
	if svc.Device == nil || userID == "" || browserDeviceID(c) == "" && !strings.HasPrefix(c.Request.UserAgent(), "Mozilla/") {
		return ""
	}
	device := browserLoginDevice(c)
	if browserDeviceID(c) != "" {
		row, err := svc.Repo.UserDevice.Find(c.Request.Context(), userID, device.DeviceID)
		if err != nil || row != nil {
			return device.DeviceID
		}
	}
	if _, err := svc.Device.Admission(device)(c.Request.Context(), userID, ""); err != nil {
		return ""
	}
	setBrowserDeviceCookie(c, device.DeviceID)
	return device.DeviceID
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
