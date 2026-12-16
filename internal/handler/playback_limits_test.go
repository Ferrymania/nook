package handler

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service"
)

func TestPlaybackLimitsAcrossWebEmbyAndSTRM(t *testing.T) {
	repos := newPlaybackSessionsTestService(t).Repo
	for key, value := range map[string]string{
		service.SettingGlobalPlaybackLimit: "3", service.SettingMaxConcurrentPlay: "2", service.SettingPlayWindowSeconds: "60",
	} {
		if err := repos.Setting.Set(t.Context(), key, value); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{}
	cfg.Cache.CacheDir = t.TempDir()
	svc := service.New(cfg, zap.NewNop(), repos)
	t.Cleanup(svc.Close)
	if limits := svc.Sessions.PlaybackLimits(); limits.Enabled() || limits.GlobalLimit() != 0 || limits.Global != 3 || limits.UserLimit() != 0 || limits.PerUser != 2 || limits.TimeoutSeconds != 60 {
		t.Fatalf("startup limits %+v", limits)
	}
	user := model.User{Base: model.Base{ID: "user-1"}, Username: "viewer", PasswordHash: "x", Role: "admin", IsActive: true}
	lib := model.Library{Name: "Movies", Path: t.TempDir(), Type: "movie", Enabled: true}
	if err := svc.Repo.User.Create(t.Context(), &user); err != nil {
		t.Fatal(err)
	}
	if err := svc.Repo.Library.Create(t.Context(), &lib); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(lib.Path, "sample.mp4")
	if err := os.WriteFile(path, []byte("movie"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, m := range []model.Media{
		{Base: model.Base{ID: "one"}, Title: "Sample", Path: path, Container: "mp4"},
		{Base: model.Base{ID: "missing"}, Title: "Missing", Path: path + ".mp4", Container: "mp4"},
		{Base: model.Base{ID: "cloud"}, Title: "Cloud", Path: path + ".strm", Container: "strm", STRMURL: "https://remote.example/api/strm/play/cloud115/video.mp4?acct=drive&pickcode=one"},
	} {
		m.LibraryID = lib.ID
		if err := svc.Repo.DB.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}

	const secret = "play-limit-test"
	router := gin.New()
	registerEmbyRoutes(router, secret, svc)
	router.PUT("/setting", updateSettingHandler(svc))
	router.GET("/api/strm/play/:provider/:file", strmPlayHandler(svc))
	web := router.Group("/api", middleware.AuthRequired(secret), activeUserRequired(svc))
	web.GET("/stream/:id", streamHandler(svc))
	web.GET("/hls/:id/index.m3u8", hlsPlaylistHandler(svc))
	web.GET("/media/:id", getMediaHandler(svc))
	web.POST("/history", recordProgressHandler(svc))
	// The admin must occupy a slot and be subject to the same limits as viewers.
	token := signedTestToken(t, secret)
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		if strings.Contains(path, "range=1") {
			req.Header.Set("Range", "bytes=1-3")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d, %s", method, path, w.Code, want, w.Body.String())
		}
		if want == 429 && (w.Header().Get("Location") != "" || !strings.Contains(w.Body.String(), "上限")) {
			t.Fatalf("bad refusal: %v %s", w.Header(), w.Body.String())
		}
		return w
	}
	request("PUT", "/setting", `{"key":"device.max_concurrent_play","value":"-1"}`, 400)
	request("PUT", "/setting", `{"key":"device.max_concurrent_play","value":"1"}`, 204)
	request("PUT", "/setting", `{"key":"playback.limit.global","value":"1"}`, 204)
	request("PUT", "/setting", `{"key":"device.antishare_enabled","value":"true"}`, 204)
	payload, err := svc.Emby.FindUser(t.Context(), user.ID)
	if err != nil || payload["Policy"].(map[string]any)["SimultaneousStreamLimit"] != 1 {
		t.Fatalf("Emby policy %v %v", payload["Policy"], err)
	}
	request("HEAD", "/Videos/one/stream?DeviceId=probe", "", 200)
	request("GET", "/api/stream/missing?player_id=missing", "", 404)
	w := request("GET", "/Items/one/PlaybackInfo?DeviceId=tv", "", 200)
	var info struct {
		MediaSources  []struct{ DirectStreamUrl string }
		PlaySessionId string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || len(info.MediaSources) != 1 {
		t.Fatalf("playback info %v %s", err, w.Body.String())
	}
	stream := info.MediaSources[0].DirectStreamUrl
	u, err := url.Parse(stream)
	if err != nil || u.Query().Get("DeviceId") != "tv" || u.Query().Get("PlaySessionId") != info.PlaySessionId {
		t.Fatalf("stream URL %q", stream)
	}
	request("GET", "/api/stream/one?player_id=tab", "", 200)
	request("GET", "/api/stream/one?player_id=tab&range=1", "", 206)
	request("GET", "/api/media/one", "", 200)
	request("GET", "/api/media/one?player_id=tab2", "", 429)
	request("GET", "/api/hls/one/index.m3u8?player_id=tab2", "", 429)
	request("GET", stream, "", 429)
	request("GET", "/Videos/one/master.m3u8?DeviceId=tv", "", 429)
	request("POST", "/api/history", `{"media_id":"one","player_id":"tab","session_id":"s","sequence":1,"is_paused":true}`, 204)
	request("GET", stream, "", 429)
	request("POST", "/api/history", `{"media_id":"one","player_id":"tab","session_id":"s","sequence":2,"is_paused":true,"stopped":true}`, 204)
	request("GET", stream, "", 200)
	request("GET", "/api/stream/one?player_id=tab", "", 429)
	request("POST", "/Sessions/Playing/Stopped?DeviceId=tv", `{"ItemId":"one","PlaySessionId":"`+info.PlaySessionId+`"}`, 204)
	request("GET", "/api/stream/cloud?player_id=tab", "", 302)
	request("GET", "/api/strm/play/cloud115/video.mp4?acct=drive&pickcode=two", "", 429)
	request("GET", "/api/stream/cloud?player_id=another", "", 429)
	request("PUT", "/setting", `{"key":"playback.limit.global","value":"0"}`, 204)
	request("GET", "/api/stream/cloud?player_id=another", "", 429)
	request("PUT", "/setting", `{"key":"device.max_concurrent_play","value":"2"}`, 204)
	request("GET", "/api/stream/cloud?player_id=another", "", 302)
	request("PUT", "/setting", `{"key":"playback.limit.global","value":"2"}`, 204)
	request("PUT", "/setting", `{"key":"device.antishare_enabled","value":"false"}`, 204)
	request("GET", stream, "", 200)
	payload, err = svc.Emby.FindUser(t.Context(), user.ID)
	if err != nil || payload["Policy"].(map[string]any)["SimultaneousStreamLimit"] != 0 {
		t.Fatalf("disabled Emby policy %v %v", payload["Policy"], err)
	}
	request("PUT", "/setting", `{"key":"device.antishare_enabled","value":"true"}`, 204)
	request("GET", stream, "", 200)
	request("GET", "/api/stream/one?player_id=tab", "", 200)
	request("GET", "/api/strm/play/cloud115/video.mp4?acct=drive&pickcode=two", "", 429)
}
