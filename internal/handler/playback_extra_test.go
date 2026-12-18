package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Ferrymania/nook/internal/testutil"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/service"
)

func TestStreamCloudMediaWithoutSTRMURLReturnsBadGateway(t *testing.T) {
	router, _, secret := newPlaybackScopeTestRouter(t)
	loginToken := signedTestToken(t, secret)

	req := httptest.NewRequest(http.MethodGet, "http://nas.local/api/stream/media-missing-strm", nil)
	req.Header.Set("Authorization", "Bearer "+loginToken)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d body=%s, want 502", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), service.ErrCloudPlaybackUnavailable.Error()) {
		t.Fatalf("body = %q, want cloud playback unavailable error", w.Body.String())
	}
}

func TestAPIStreamAllowsRedirectPlaybackWhenSTRMModeDisabled(t *testing.T) {
	router, svc, secret := newPlaybackScopeTestRouter(t)
	if err := svc.Repo.Setting.Set(t.Context(), service.CloudPlaybackSTRMEnabledSettingKey, "false"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Repo.Setting.Set(t.Context(), service.CloudPlaybackRedirectEnabledSettingKey, "true"); err != nil {
		t.Fatal(err)
	}
	loginToken := signedTestToken(t, secret)

	req := httptest.NewRequest(http.MethodGet, "http://nas.local/api/stream/media-1?api_key="+url.QueryEscape(loginToken), nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d body=%s, want 302", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "/api/cloud/play/openlist?") || !strings.Contains(loc, "token="+url.QueryEscape(loginToken)) {
		t.Fatalf("redirect Location should target tokenized cloud play endpoint, got %q", loc)
	}
}

func newPlaybackScopeTestRouter(t *testing.T) (*gin.Engine, *service.Container, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(
		&model.User{},
		&model.UserPermission{},
		&model.RefreshToken{},
		&model.Setting{},
		&model.Library{},
		&model.Media{},
		&model.Series{},
		&model.MediaSegment{},
		&model.MediaSegmentFetch{},
		&model.MediaSegmentTask{},
	); err != nil {
		t.Fatal(err)
	}
	repos := repository.New(db)
	cfg := &config.Config{}
	cfg.Secrets.JWTSecret = "playback-scope-secret"
	log := zap.NewNop()
	permissions := service.NewPermissionService(log, repos)
	auth := service.NewAuthService(cfg, log, repos, service.NewTokenService(cfg, log, repos), permissions)
	svc := &service.Container{
		Cfg:         cfg,
		Repo:        repos,
		Auth:        auth,
		Media:       service.NewMediaService(cfg, log, repos),
		Stream:      service.NewStreamService(cfg, log, repos, nil),
		Subtitle:    service.NewSubtitleService(cfg, log, repos),
		Permissions: permissions,
	}
	if err := repos.User.Create(t.Context(), &model.User{
		Base:     model.Base{ID: "user-1"},
		Username: "viewer",
		Role:     "admin",
		Tier:     "plus",
		IsActive: true,
	}); err != nil {
		t.Fatal(err)
	}
	lib := model.Library{Base: model.Base{ID: "lib-1"}, Name: "OpenList", Path: "cloud://openlist/Movies", Type: "movie", Enabled: true}
	if err := repos.DB.Create(&lib).Error; err != nil {
		t.Fatal(err)
	}
	rows := []model.Media{
		{
			Base:        model.Base{ID: "media-1"},
			LibraryID:   lib.ID,
			Title:       "Cloud 1",
			Path:        "cloud://openlist/Movies/Movie.mkv",
			DurationSec: 2 * 60 * 60,
			STRMURL:     "/api/cloud/play/openlist?ref=/Movies/Movie.mkv",
		},
		{
			Base:      model.Base{ID: "media-2"},
			LibraryID: lib.ID,
			Title:     "Cloud 2",
			Path:      "cloud://openlist/Movies/Other.mkv",
			STRMURL:   "/api/cloud/play/openlist?ref=/Movies/Other.mkv",
		},
		{
			Base:      model.Base{ID: "media-missing-strm"},
			LibraryID: lib.ID,
			Title:     "Cloud missing STRM",
			Path:      "cloud://openlist/Movies/Missing.mkv",
		},
	}
	if err := repos.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	api := router.Group("/api")
	api.Use(middleware.AuthRequired(cfg.Secrets.JWTSecret))
	registerAuthedPlaybackExtraRoutes(api, svc)
	api.GET("/stream/:id", streamHandler(svc))
	api.GET("/hls/:id/index.m3u8", hlsPlaylistHandler(svc))
	api.GET("/media/:id/subtitles", listSubtitlesHandler(svc))
	return router, svc, cfg.Secrets.JWTSecret
}

func TestExternalPlayerRoutesRemoved(t *testing.T) {
	router := gin.New()
	registerAuthedPlaybackExtraRoutes(router.Group("/api"), &service.Container{})
	for _, route := range router.Routes() {
		switch route.Path {
		case "/api/playback/:id/external-url", "/api/playback/:id/external-players":
			t.Errorf("unexpected external playback route %s", route.Path)
		}
	}
}

func TestPlaybackInfoReturnsSessionAuthenticatedPaths(t *testing.T) {
	router, _, secret := newPlaybackScopeTestRouter(t)
	loginToken := signedTestToken(t, secret)

	req := httptest.NewRequest(http.MethodGet, "http://nas.local/api/playback/media-1/info", nil)
	req.Header.Set("Authorization", "Bearer "+loginToken)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var payload struct {
		StreamURL string `json:"stream_url"`
		HlsURL    string `json:"hls_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.StreamURL != "/api/stream/media-1" || payload.HlsURL != "/api/hls/media-1/index.m3u8" {
		t.Fatalf("unexpected playback URLs: %+v", payload)
	}
	stream := httptest.NewRequest(http.MethodGet, payload.StreamURL, nil)
	for _, cookie := range w.Result().Cookies() {
		stream.AddCookie(cookie)
	}
	res := httptest.NewRecorder()
	router.ServeHTTP(res, stream)
	if res.Code != http.StatusFound || !strings.Contains(res.Header().Get("Location"), "/api/cloud/play/openlist?") {
		t.Fatalf("authenticated stream did not redirect to cloud playback: status=%d", res.Code)
	}

	for _, path := range []string{payload.StreamURL, payload.HlsURL} {
		unauth := httptest.NewRecorder()
		router.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, path, nil))
		if unauth.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous GET %s returned %d", path, unauth.Code)
		}
	}
}

func TestSubtitleListOnlyProbesEmbeddedTracksForHLS(t *testing.T) {
	router, svc, secret := newPlaybackScopeTestRouter(t)
	loginToken := signedTestToken(t, secret)
	resolveCalls := 0
	svc.Subtitle.SetStrmPlayTargetResolver(func(context.Context, string) (*service.StrmPlayResult, error) {
		resolveCalls++
		return nil, errors.New("probe resolver called")
	})

	request := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://nas.local"+path, nil)
		req.Header.Set("Authorization", "Bearer "+loginToken)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	if w := request("/api/media/media-1/subtitles"); w.Code != http.StatusOK {
		t.Fatalf("direct subtitle status = %d body=%s", w.Code, w.Body.String())
	}
	if resolveCalls != 0 {
		t.Fatalf("direct subtitle request resolved cloud media %d times, want 0", resolveCalls)
	}

	if w := request("/api/media/media-1/subtitles?include_embedded=true"); w.Code != http.StatusOK {
		t.Fatalf("HLS subtitle status = %d body=%s", w.Code, w.Body.String())
	}
	if resolveCalls != 1 {
		t.Fatalf("HLS subtitle request resolved cloud media %d times, want 1", resolveCalls)
	}
}
