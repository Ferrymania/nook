package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

func TestPlaybackPolicyAcrossEmbyWebAndHLS(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	ctx := t.Context()
	lib := model.Library{Name: "Movies", Type: "movie", Path: "/movies", Enabled: true}
	user := model.User{Username: "viewer", IsActive: true, PasswordHash: "x", Role: "admin"}
	if err := e.repo.User.Create(ctx, &user); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.Library.Create(ctx, &lib); err != nil {
		t.Fatal(err)
	}
	m := model.Media{LibraryID: lib.ID, Title: "Movie", Path: "/movies/movie.mp4"}
	if err := e.repo.DB.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	e.cfg.Cache.CacheDir = t.TempDir()
	transcoder := NewTranscoderService(e.cfg, e.log, e.repo, nil)
	web := NewCloud115PlaybackService(e.cfg, e.log, e.repo, nil).SetTranscoder(transcoder)
	stream := NewStreamService(e.cfg, e.log, e.repo, transcoder)
	// Reuse a prepared playlist without launching ffmpeg or replacing a live job.
	job := &hlsJob{subtitleStream: -1, startedAt: time.Now()}
	transcoder.jobs[m.ID] = job
	if err := os.MkdirAll(transcoder.HLSDir(m.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcoder.PlaylistPath(m.ID), []byte("#EXTM3U\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		direct, enabled string
		engine, allow   bool
	}{
		{"false", "true", true, true},
		{"true", "true", true, false},
		{"false", "false", true, false},
		{"true", "false", false, false},
		{"false", "true", false, false},
		{"false", "true", true, true},
	} {
		e.cfg.Transcoder.Enabled = tc.engine
		for key, val := range map[string]string{PlaybackDirectOnlySettingKey: tc.direct, "transcode.enabled": tc.enabled} {
			if err := e.repo.Setting.Set(ctx, key, val); err != nil {
				t.Fatal(err)
			}
		}
		u, err := e.FindUser(ctx, user.ID)
		if err != nil || u == nil {
			t.Fatalf("user: %v", err)
		}
		policy := u["Policy"].(map[string]any)
		for _, key := range []string{"EnableVideoPlaybackTranscoding", "EnableAudioPlaybackTranscoding", "EnablePlaybackRemuxing"} {
			if policy[key] != tc.allow {
				t.Fatalf("%+v: %s = %v", tc, key, policy[key])
			}
		}
		item, err := e.Item(ctx, m.ID, user.ID)
		if err != nil || item == nil {
			t.Fatalf("item: %v", err)
		}
		pb, err := e.PlaybackInfo(ctx, m.ID, user.ID)
		if err != nil || pb == nil {
			t.Fatalf("playback: %v", err)
		}
		for _, payload := range []map[string]any{item, pb} {
			src := payload["MediaSources"].([]map[string]any)[0]
			if src["SupportsTranscoding"] != tc.allow || src["SupportsDirectPlay"] != true {
				t.Fatalf("%+v: inconsistent capabilities: %v", tc, src)
			}
		}
		src := pb["MediaSources"].([]map[string]any)[0]
		if _, ok := src["TranscodingUrl"]; ok != tc.allow || src["DirectStreamUrl"] != "/Videos/"+m.ID+"/stream.mp4" {
			t.Fatalf("%+v: incorrect URLs: %v", tc, src)
		}
		transcoder.availCheckedAt, transcoder.availValue = time.Now(), true
		info, err := web.PlaybackInfo(ctx, m.ID, 0)
		if err != nil || len(info.LocalQualities) == 0 || info.LocalQualities[0].Available != tc.allow || slices.Contains(info.Fallback, "local_hls") != tc.allow {
			t.Fatalf("%+v: web playback info: %v %v", tc, info, err)
		}
		rec := httptest.NewRecorder()
		err = stream.ServeHLSPlaylist(rec, httptest.NewRequest(http.MethodGet, "/index.m3u8", nil), m.ID)
		if tc.allow && (err != nil || rec.Body.String() != "#EXTM3U\n") || !tc.allow && !errors.Is(err, ErrTranscodeDisabled) {
			t.Fatalf("%+v: playlist = %q, err = %v", tc, rec.Body.String(), err)
		}
		if transcoder.jobs[m.ID] != job {
			t.Fatal("checking playback policy replaced the active transcode job")
		}
	}
}

func TestPlaybackPolicyOneQueryPerEmbyRequest(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	e.cfg.Transcoder.Enabled = true
	ctx := t.Context()
	lib := model.Library{Name: "Movies", Type: "movie", Path: "/movies", Enabled: true}
	if err := e.repo.Library.Create(ctx, &lib); err != nil {
		t.Fatal(err)
	}
	rows := []model.Media{
		{LibraryID: lib.ID, Title: "A", TMDbID: 1, Path: "/movies/a.strm", STRMURL: "https://cdn.example/a.mp4"},
		{LibraryID: lib.ID, Title: "A", TMDbID: 1, Path: "/movies/b.strm", STRMURL: "https://cdn.example/b.mp4"},
		{LibraryID: lib.ID, Title: "B", TMDbID: 2, Path: "/movies/c.mp4"},
	}
	if err := e.repo.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	queries := 0
	count := func(tx *gorm.DB) {
		if tx.Statement.Table == "settings" {
			queries++
		}
	}
	if err := e.repo.DB.Callback().Query().After("gorm:query").Register("test:playback", count); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.DB.Callback().Row().After("gorm:row").Register("test:playback", count); err != nil {
		t.Fatal(err)
	}
	items, err := e.payloadsForMedia(ctx, []model.Media{rows[0], rows[2]}, "")
	if err != nil || len(items) != 2 || queries != 1 {
		t.Fatalf("items = %d, settings queries = %d, err = %v", len(items), queries, err)
	}
	queries = 0
	page, err := e.Items(ctx, ItemsParams{IDs: []string{rows[0].ID, rows[2].ID}})
	if err != nil || page["TotalRecordCount"] != 2 || queries != 1 {
		t.Fatalf("items by ID = %v, settings queries = %d, err = %v", page["TotalRecordCount"], queries, err)
	}
	for _, mode := range []string{CloudPlaybackModeSTRM, CloudPlaybackModeRedirectProxy} {
		if err := e.repo.Setting.Set(ctx, CloudPlaybackModeSettingKey, mode); err != nil {
			t.Fatal(err)
		}
		queries = 0
		pb, err := e.PlaybackInfo(ctx, rows[0].ID, "")
		if err != nil || pb == nil || queries != 1 {
			t.Fatalf("%s: settings queries = %d, err = %v", mode, queries, err)
		}
		sources := pb["MediaSources"].([]map[string]any)
		if len(sources) != 2 {
			t.Fatalf("expected both versions, got %d", len(sources))
		}
		for _, source := range sources {
			url, _ := source["DirectStreamUrl"].(string)
			if url == "" || strings.HasPrefix(url, "/api/stream/") != (mode == CloudPlaybackModeSTRM) || source["SupportsTranscoding"] != false || source["TranscodingUrl"] != nil {
				t.Fatalf("%s: unexpected cloud source: %v", mode, source)
			}
		}
	}
}
