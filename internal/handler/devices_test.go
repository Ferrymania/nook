package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/testutil"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/service"
)

// newDeviceTestEnv 搭一个挂载用户与设备路由的最小环境，并预置两个用户，
// 用于验证「只能操作自己的设备」这条边界。
func newDeviceTestEnv(t *testing.T) (*gin.Engine, *service.Container) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.UserDevice{}, &model.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repos := repository.New(db)
	svc := &service.Container{Repo: repos, Log: zap.NewNop()}
	svc.Device = service.NewDeviceService(zap.NewNop(), repos)
	svc.Device.SetSessionTracker(service.NewSessionTrackerService(zap.NewNop()))
	svc.Telegram = service.NewTelegramService(zap.NewNop(), repos)

	const secret = "test-secret"
	router := gin.New()
	authed := router.Group("/api", func(c *gin.Context) {
		// 测试里直接注入会话身份，绕开真实 JWT 解析。
		if uid := c.GetHeader("X-Test-User"); uid != "" {
			c.Set(middleware.CtxUserID, uid)
			c.Set(middleware.CtxUserRole, c.GetHeader("X-Test-Role"))
		}
		c.Next()
	})
	registerAuthedUserAndLicenseRoutes(authed, svc)
	authed.GET("/admin/users/:id/devices", adminUserDevicesHandler(svc))
	authed.POST("/admin/users/:id/devices/:deviceID/kick", adminKickUserDeviceHandler(svc))
	_ = secret
	return router, svc
}

func seedDeviceUsers(t *testing.T, svc *service.Container) {
	t.Helper()
	ctx := context.Background()
	for _, id := range []string{"user-a", "user-b"} {
		if err := svc.Repo.User.Create(ctx, &model.User{
			Base: model.Base{ID: id}, Username: id, PasswordHash: "x", Role: "user", IsActive: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func doJSON(t *testing.T, router *gin.Engine, method, path, userID, role string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Test-User", userID)
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// /me/devices 只能返回调用者自己的设备。
func TestMyDevicesScopedToCaller(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)
	ctx := context.Background()

	svc.Device.RecordLogin(ctx, "user-a", "dev-a", "A-Phone", "Infuse", "1.1.1.1")
	svc.Device.RecordLogin(ctx, "user-b", "dev-b", "B-Phone", "Infuse", "2.2.2.2")

	w := doJSON(t, router, http.MethodGet, "/api/me/devices", "user-a", "user")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var payload struct {
		Devices []struct {
			DeviceID string `json:"device_id"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Devices) != 1 || payload.Devices[0].DeviceID != "dev-a" {
		t.Fatalf("devices = %+v, want only dev-a", payload.Devices)
	}
	// 设备指纹属于内部判定标识，不能下发。
	if strings.Contains(w.Body.String(), "fingerprint") {
		t.Fatalf("response must not expose fingerprint: %s", w.Body.String())
	}
}

// 踢别人的设备必须失败：/me 路由用会话身份，deviceID 属于他人时查不到。
func TestKickForeignDeviceFails(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)
	svc.Device.RecordLogin(context.Background(), "user-b", "dev-b", "B-Phone", "Infuse", "2.2.2.2")

	w := doJSON(t, router, http.MethodPost, "/api/me/devices/dev-b/kick", "user-a", "user")
	if w.Code == http.StatusNoContent {
		t.Fatal("user-a must not be able to kick user-b's device")
	}
}

func TestMyKickOwnDeviceSucceeds(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)
	svc.Device.RecordLogin(context.Background(), "user-a", "dev-a", "A-Phone", "Infuse", "1.1.1.1")

	w := doJSON(t, router, http.MethodPost, "/api/me/devices/dev-a/kick", "user-a", "user")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
}

// 管理员接口对不存在的用户返回 404，避免把「用户不存在」和「用户没有设备」
// 混成同一个空列表。
func TestAdminDevicesUnknownUserReturns404(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)

	w := doJSON(t, router, http.MethodGet, "/api/admin/users/nope/devices", "admin-1", "admin")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestPersonalTelegramRoutesRemoved(t *testing.T) {
	router, _ := newDeviceTestEnv(t)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/me/telegram"},
		{http.MethodPost, "/api/me/telegram/bind-code"},
		{http.MethodDelete, "/api/me/telegram"},
	} {
		w := doJSON(t, router, route.method, route.path, "user-a", "user")
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s status = %d, want 404", route.method, route.path, w.Code)
		}
	}
}

func TestAdminSettingsMasksBotToken(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	ctx := context.Background()
	if err := svc.Repo.Setting.Set(ctx, service.SettingTelegramBotToken, "123456:AAHsecretTOKEN"); err != nil {
		t.Fatal(err)
	}
	router.GET("/api/admin/settings", listSettingsHandler(svc))
	router.PUT("/api/admin/settings", updateSettingHandler(svc))

	w := doJSON(t, router, http.MethodGet, "/api/admin/settings", "admin-1", "admin")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "AAHsecretTOKEN") {
		t.Fatalf("bot token leaked: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "***") {
		t.Fatalf("bot token should be masked: %s", w.Body.String())
	}
}

// 把脱敏值原样提交回来时，必须保留库里真实 Token —— 否则一次保存就把凭据毁掉。
func TestSavingMaskedTokenKeepsRealValue(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	ctx := context.Background()
	const real = "123456:AAHsecretTOKEN"
	if err := svc.Repo.Setting.Set(ctx, service.SettingTelegramBotToken, real); err != nil {
		t.Fatal(err)
	}
	router.PUT("/api/admin/settings", updateSettingHandler(svc))

	body := `{"key":"telegram.bot_token","value":"12***EN"}`
	req := httptest.NewRequest(http.MethodPut, "/api/admin/settings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", "admin-1")
	req.Header.Set("X-Test-Role", "admin")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	got, err := svc.Repo.Setting.Get(ctx, service.SettingTelegramBotToken)
	if err != nil {
		t.Fatal(err)
	}
	if got != real {
		t.Fatalf("stored token = %q, want the original value preserved", got)
	}
}

func TestBrowserDevicesPersistAndRemainSeparateFromPlayers(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)
	ctx := t.Context()
	if err := svc.Repo.DB.AutoMigrate(&model.RefreshToken{}, &model.AccessLog{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Secrets: config.SecretsConfig{JWTSecret: "browser-device-test"}}
	svc.Auth = service.NewAuthService(cfg, svc.Log, svc.Repo, service.NewTokenService(cfg, svc.Log, svc.Repo), nil)
	svc.Audit = service.NewAuditService(svc.Log, svc.Repo)
	const password = "test-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Repo.User.UpdateFields(ctx, "user-a", map[string]any{"password_hash": string(hash)}); err != nil {
		t.Fatal(err)
	}
	router.POST("/api/auth/login", loginHandler(svc))

	request := func(method, path, userID string, browser *http.Cookie, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://nook.test"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", userID)
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/120.0 Safari/537.36")
		if browser != nil {
			req.AddCookie(browser)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	findBrowserCookie := func(w *httptest.ResponseRecorder) *http.Cookie {
		t.Helper()
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == browserDeviceCookie {
				return cookie
			}
		}
		t.Fatalf("browser cookie missing: status=%d body=%s", w.Code, w.Body)
		return nil
	}
	const loginBody = `{"username":"user-a","password":"test-password"}`
	w := request(http.MethodPost, "/api/auth/login", "", nil, loginBody)
	if w.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", w.Code, w.Body)
	}
	first := findBrowserCookie(w)
	if !first.HttpOnly || !first.Secure || first.Path != "/api" {
		t.Fatalf("browser cookie attributes = %+v", first)
	}
	if w := request(http.MethodPost, "/api/auth/login", "", first, loginBody); w.Code != http.StatusOK {
		t.Fatalf("repeat login status = %d: %s", w.Code, w.Body)
	}

	svc.Device.RecordLogin(ctx, "user-a", "player-a", "Chrome · Mac", "SenPlayer", "192.0.2.2")
	browserID := "browser:" + first.Value
	tracker := service.NewSessionTrackerService(svc.Log)
	svc.Device.SetSessionTracker(tracker)
	tracker.RecordPlaybackState(ctx, "user-a", "user-a", "web:movie-session", "", service.BrowserClientName, "192.0.2.1", service.PlaybackState{
		ItemID: "movie", BrowserDeviceID: browserID,
	})

	list := func(userID string, browser *http.Cookie) ([]devicePayload, *httptest.ResponseRecorder) {
		t.Helper()
		w := request(http.MethodGet, "/api/me/devices", userID, browser, "")
		var payload deviceListPayload
		if err := json.Unmarshal(w.Body.Bytes(), &payload); w.Code != http.StatusOK || err != nil {
			t.Fatalf("list status = %d, err = %v: %s", w.Code, err, w.Body)
		}
		return payload.Devices, w
	}
	rows, _ := list("user-a", first)
	var current devicePayload
	for _, row := range rows {
		if row.Current {
			current = row
		}
	}
	if len(rows) != 2 || current.DeviceID != browserID || current.DeviceName != "Chrome · Mac" || current.Client != service.BrowserClientName || !current.Playing {
		t.Fatalf("login and playback should share one browser row: %+v", rows)
	}

	rows, w = list("user-a", nil)
	second := findBrowserCookie(w)
	if len(rows) != 3 || second.Value == first.Value {
		t.Fatalf("browser without a cookie should get its own row: %+v", rows)
	}

	// A fresh service and tracker still show both browser records.
	svc.Device = service.NewDeviceService(svc.Log, svc.Repo)
	rows, _ = list("user-a", second)
	if len(rows) != 3 {
		t.Fatalf("record lost after restart: %+v", rows)
	}
	rows, _ = list("user-b", second)
	if len(rows) != 1 || !rows[0].Current {
		t.Fatalf("browser list leaked other account's devices: %+v", rows)
	}
	n, err := svc.Repo.UserDevice.CountActiveClients(ctx, "user-a", time.Now().Add(-time.Hour))
	if err != nil || n != 3 {
		t.Fatalf("want one player and two browsers: %d, %v", n, err)
	}
	if err := svc.Device.KickDevice(ctx, "user-a", browserID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Device.KickAllDevices(ctx, "user-a"); err != nil {
		t.Fatal(err)
	}
	rows, _ = list("user-a", first)
	for _, row := range rows {
		if !row.Kicked {
			t.Fatalf("bulk kick must also mark browsers: %+v", rows)
		}
	}
}

func TestSharedDeviceLoginLimit(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)
	ctx := t.Context()
	if err := svc.Repo.DB.AutoMigrate(model.AllModels()...); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Secrets: config.SecretsConfig{JWTSecret: "device-limit-test"}}
	secret := cfg.Secrets.JWTSecret
	tokens := service.NewTokenService(cfg, svc.Log, svc.Repo)
	svc.Auth = service.NewAuthService(cfg, svc.Log, svc.Repo, tokens, nil)
	svc.Emby = service.NewEmbyService(cfg, svc.Log, svc.Repo)
	svc.Audit = service.NewAuditService(svc.Log, svc.Repo)
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Repo.User.UpdateFields(ctx, "user-a", map[string]any{"password_hash": string(hash)}); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{service.SettingAntiShareEnabled: "true", service.SettingMaxLoggedClients: "1"} {
		if err := svc.Repo.Setting.Set(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	router.POST("/login", loginHandler(svc))
	router.POST("/web", middleware.AuthRequired(secret), activeUserRequired(svc), ok)
	router.POST("/logout", middleware.AuthRequired(secret), activeUserRequired(svc), logoutHandler(svc))
	router.POST("/player/login", embyAuthByNameHandler(svc))
	router.POST("/player", middleware.EmbyAuthRequired(secret), activeEmbyUserRequired(svc), ok)
	router.POST("/player/logout", embySessionLogoutHandler(svc, secret))
	call := func(path, token string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"username":"user-a","password":"test-password"}`))
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(path, "/player") {
			req.Header.Set("X-Emby-Authorization", `Emby Client="SenPlayer", Device="TV", DeviceId="tv1"`)
			req.Header.Set("X-Emby-Token", token)
		} else if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s returned %d, want %d", path, w.Code, want)
		}
		if want == 403 && (!strings.Contains(w.Body.String(), "1/1") || strings.Contains(strings.ToLower(w.Body.String()), "token") || len(w.Result().Cookies()) != 0) {
			t.Fatalf("unexpected response to rejected login at %s", path)
		}
		return w
	}
	first := call("/login", "", nil, 200)
	var cookie *http.Cookie
	for _, c := range first.Result().Cookies() {
		if c.Name == browserDeviceCookie {
			cookie = c
		}
	}
	var login service.LoginResponse
	if cookie == nil || json.Unmarshal(first.Body.Bytes(), &login) != nil || login.Tokens == nil {
		t.Fatal("missing browser session")
	}
	call("/login", "", cookie, 200)
	// Pre-upgrade tokens have no session ID, but a known browser cookie
	// allows the next refresh to bind the existing slot.
	legacy, err := tokens.IssuePair(ctx, login.User)
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := svc.Auth.RefreshBrowserTokens(ctx, legacy.RefreshToken, "browser:"+cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	call("/web", upgraded.AccessToken, nil, 200)
	call("/login", "", nil, 403)
	call("/player/login", "", nil, 403)
	call("/web", login.Tokens.AccessToken, cookie, 200)
	pair, err := svc.Auth.RefreshTokens(ctx, login.Tokens.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	call("/logout", pair.AccessToken, cookie, 204)
	call("/web", login.Tokens.AccessToken, cookie, 401)
	call("/web", legacy.AccessToken, cookie, 401)
	call("/web", upgraded.AccessToken, nil, 401)
	if _, err := svc.Auth.RefreshBrowserTokens(ctx, legacy.RefreshToken, "browser:"+cookie.Value); err == nil {
		t.Fatal("reused refresh revived logged-out browser")
	}
	player := call("/player/login", "", nil, 200)
	var resp struct{ AccessToken string }
	if json.Unmarshal(player.Body.Bytes(), &resp) != nil || resp.AccessToken == "" {
		t.Fatal("missing player session")
	}
	call("/login", "", cookie, 403)
	call("/player", resp.AccessToken, nil, 200)
	call("/player/logout", resp.AccessToken, nil, 204)
	call("/player", resp.AccessToken, nil, 401)
	next := call("/login", "", cookie, 200)
	call("/web", pair.AccessToken, cookie, 401)
	if _, err := svc.Auth.RefreshTokens(ctx, pair.RefreshToken); err == nil {
		t.Fatal("old refresh credential revived")
	}
	if json.Unmarshal(next.Body.Bytes(), &login) != nil {
		t.Fatal("browser login failed")
	}
	if err := svc.Device.KickDevice(ctx, "user-a", "browser:"+cookie.Value); err != nil {
		t.Fatal(err)
	}
	call("/web", login.Tokens.AccessToken, cookie, 401)
	call("/web", legacy.AccessToken, cookie, 401)
	call("/web", upgraded.AccessToken, nil, 401)
	if _, err := svc.Auth.RefreshBrowserTokens(ctx, legacy.RefreshToken, "browser:"+cookie.Value); err == nil {
		t.Fatal("reused refresh revived logged-out browser")
	}
	if _, err := svc.Auth.RefreshTokens(ctx, login.Tokens.RefreshToken); err == nil {
		t.Fatal("kicked browser refreshed")
	}
	call("/player/login", "", nil, 200)
	call("/player", resp.AccessToken, nil, 401)
}
