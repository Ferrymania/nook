package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/service"
	"github.com/Ferrymania/nook/internal/testutil"
)

func TestLoginLockoutSharedByWebAndEmby(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := testutil.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.UserDevice{}, &model.UserPermission{}, &model.RefreshToken{}, &model.Setting{}, &model.AccessLog{}); err != nil {
		t.Fatal(err)
	}
	repos := repository.New(db)
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	admin := &model.User{Username: "operator", Role: "admin", PasswordHash: string(hash)}
	if err := repos.User.Create(t.Context(), admin); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Secrets: config.SecretsConfig{JWTSecret: "test-secret"}}
	log := zap.NewNop()
	svc := &service.Container{
		Repo:  repos,
		Auth:  service.NewAuthService(cfg, log, repos, service.NewTokenService(cfg, log, repos), nil),
		Audit: service.NewAuditService(log, repos),
		Emby:  service.NewEmbyService(cfg, log, repos),
	}
	router := gin.New()
	api := router.Group("/api")
	registerPublicAuthRoutes(api, svc, log)
	registerAdminRoutes(api, cfg, svc)
	registerAuthedUserAndLicenseRoutes(api.Group("", middleware.AuthRequired(cfg.Secrets.JWTSecret), activeUserRequired(svc)), svc)
	registerEmbyRoutes(router, cfg.Secrets.JWTSecret, svc)

	request := func(method, path, body, token string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-Emby-Token", token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d, body=%s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	const webLogin = "/api/auth/login"
	const embyLogin = "/emby/Users/AuthenticateByName"
	const usersURL = "/api/admin/users"
	const correct = `{"username":"operator","password":"fixture-password"}`
	const incorrect = `{"username":"Operator","password":"incorrect"}`
	var webSession service.LoginResponse
	if err := json.Unmarshal([]byte(request(http.MethodPost, webLogin, correct, "", http.StatusOK)), &webSession); err != nil || webSession.Tokens == nil {
		t.Fatalf("read web session: %v", err)
	}
	var embySession struct {
		AccessToken string
	}
	if err := json.Unmarshal([]byte(request(http.MethodPost, embyLogin, correct, "", http.StatusOK)), &embySession); err != nil || embySession.AccessToken == "" {
		t.Fatalf("read Emby session: %v", err)
	}

	for _, path := range []string{webLogin, embyLogin, webLogin, embyLogin, webLogin} {
		request(http.MethodPost, path, incorrect, "", http.StatusUnauthorized)
	}
	for _, path := range []string{webLogin, embyLogin} {
		if wrong, locked := request(http.MethodPost, path, incorrect, "", http.StatusUnauthorized),
			request(http.MethodPost, path, correct, "", http.StatusUnauthorized); locked != wrong {
			t.Fatalf("lock state changed the public login response at %s", path)
		}
	}

	adminToken := webSession.Tokens.AccessToken
	body := request(http.MethodGet, usersURL, "", adminToken, http.StatusOK)
	var list struct {
		Users []adminUserListItem `json:"users"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list.Users) != 1 ||
		list.Users[0].ID != admin.ID || list.Users[0].LoginLockedUntil == nil ||
		!list.Users[0].LoginLockedUntil.After(time.Now()) {
		t.Fatalf("admin response did not show lockout: %v, %s", err, body)
	}
	if profile := request(http.MethodGet, "/api/me", "", adminToken, http.StatusOK); strings.Contains(profile, "login_locked_until") {
		t.Fatal("lock state should only be returned by user management")
	}
	request(http.MethodGet, "/emby/Users/Me", "", embySession.AccessToken, http.StatusOK)

	request(http.MethodPatch, usersURL+"/"+admin.ID+"/password", `{"password":"replacement-password"}`, adminToken, http.StatusNoContent)
	if body := request(http.MethodGet, usersURL, "", adminToken, http.StatusOK); strings.Contains(body, "login_locked_until") {
		t.Fatal("password reset should remove lock state")
	}
	request(http.MethodPost, embyLogin, `{"username":"operator","password":"replacement-password"}`, "", http.StatusOK)
}
