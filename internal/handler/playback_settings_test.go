package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func TestAdminPlaybackModeMatchesPlayerInfo(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	svc.Cfg = &config.Config{}
	router.GET("/api/admin/settings", listSettingsHandler(svc))
	router.PUT("/api/admin/settings", updateSettingHandler(svc))
	router.GET("/api/system/info", systemInfoHandler(svc))

	assertMode := func(wantDirectOnly bool) {
		t.Helper()
		settingsResponse := doJSON(t, router, http.MethodGet, "/api/admin/settings", "admin", "admin")
		var settings []model.Setting
		if err := json.Unmarshal(settingsResponse.Body.Bytes(), &settings); err != nil || settingsResponse.Code != http.StatusOK {
			t.Fatalf("settings returned %d %s (%v)", settingsResponse.Code, settingsResponse.Body.String(), err)
		}
		var mode string
		for _, setting := range settings {
			if setting.Key == service.PlaybackDirectOnlySettingKey {
				mode = setting.Value
			}
		}
		if mode != strconv.FormatBool(wantDirectOnly) {
			t.Fatalf("settings direct-only = %q, want %t", mode, wantDirectOnly)
		}
		infoResponse := doJSON(t, router, http.MethodGet, "/api/system/info", "admin", "admin")
		var info struct {
			DirectOnly *bool `json:"direct_play_only"`
		}
		if err := json.Unmarshal(infoResponse.Body.Bytes(), &info); err != nil || infoResponse.Code != http.StatusOK ||
			info.DirectOnly == nil || *info.DirectOnly != wantDirectOnly {
			t.Fatalf("system info returned %d %s (%v), want direct-only %t", infoResponse.Code, infoResponse.Body.String(), err, wantDirectOnly)
		}
	}

	assertMode(true)
	req := httptest.NewRequest(http.MethodPut, "/api/admin/settings", strings.NewReader(`{"key":"transcode.enabled","value":"true"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("save transcode opt-in returned %d %s", w.Code, w.Body.String())
	}
	assertMode(false)

	svc.Cfg = &config.Config{}
	service.ApplyRuntimeSettings(t.Context(), svc.Cfg, svc.Repo, svc.Log)
	assertMode(false)
}

func TestPlaybackSettingsRoutesAreAccountScoped(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)
	svc.Profile = service.NewProfileService(zap.NewNop(), svc.Repo)
	request := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/me/playback-settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", "user-a")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	w := request(`{"user_id":"user-b","autoplay_next":false,"skip_intro":true,"preferred_audio_lang":"ja","allowed_library_ids":[]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	got := doJSON(t, router, http.MethodGet, "/api/me/playback-settings", "user-a", "user")
	var settings model.PlaybackSettings
	if err := json.Unmarshal(got.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if got.Code != http.StatusOK || !settings.SkipIntro || settings.AutoplayNext || settings.PreferredAudioLang != "ja" {
		t.Fatalf("settings = %+v response = %s", settings, got.Body.String())
	}
	other, err := svc.Profile.GetPlaybackSettings(t.Context(), "user-b")
	if err != nil || other.SkipIntro || !other.AutoplayNext {
		t.Fatalf("another account changed: %+v %v", other, err)
	}
}

func TestPlaybackSettingsLibraryPickerKeepsAccountAccess(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	seedDeviceUsers(t, svc)
	if err := svc.Repo.DB.AutoMigrate(model.AllModels()...); err != nil {
		t.Fatal(err)
	}
	svc.Media = service.NewMediaService(&config.Config{}, zap.NewNop(), svc.Repo)
	for _, id := range []string{"lib-a", "lib-b", "lib-denied"} {
		if err := svc.Repo.Library.Create(t.Context(), &model.Library{Base: model.Base{ID: id}, Name: id, Path: "/media/" + id, Type: "movie", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Repo.User.UpdateFields(t.Context(), "user-a", map[string]any{
		"allowed_library_ids": `["lib-a","lib-b"]`,
		"playback_settings":   `{"allowed_library_ids":["lib-a"]}`,
	}); err != nil {
		t.Fatal(err)
	}
	router.GET("/api/libraries", func(c *gin.Context) {
		c.Set(middleware.CtxUserID, "user-a")
		c.Set(middleware.CtxUserRole, "user")
		listLibrariesHandler(svc)(c)
	})
	for _, tt := range []struct {
		path string
		want int
	}{
		{"/api/me/playback-settings/libraries", 2},
		{"/api/libraries", 1},
	} {
		w := doJSON(t, router, http.MethodGet, tt.path, "user-a", "user")
		var rows []webLibraryPayload
		if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || len(rows) != tt.want {
			t.Fatalf("%s returned %d %s", tt.path, w.Code, w.Body.String())
		}
		for _, row := range rows {
			if row.ID == "lib-denied" {
				t.Fatal("settings picker exposed an administrator-restricted library")
			}
		}
	}
}

func TestPlayProfileRoutesRemoved(t *testing.T) {
	router, svc := newDeviceTestEnv(t)
	registerAuthedUISurfaceRoutes(router.Group("/api"), svc)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/play-profiles"}, {http.MethodPost, "/api/play-profiles"},
		{http.MethodPut, "/api/play-profiles/old"}, {http.MethodDelete, "/api/play-profiles/old"},
		{http.MethodPost, "/api/play-profiles/old/verify-pin"},
	} {
		w := doJSON(t, router, route.method, route.path, "user-a", "user")
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", route.method, route.path, w.Code)
		}
	}
}
