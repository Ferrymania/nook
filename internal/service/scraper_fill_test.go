package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
)

func TestFillEpisodeLibrary(t *testing.T) {
	s, api := newLibraryScrapeEnv(t)
	s.SetRuntimeCache(NewRuntimeCacheService(nil))
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/tv/61709/season/1" || r.URL.Query().Get("language") != "zh-CN" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"episodes":[{"season_number":1,"episode_number":2,"name":"第二集","overview":"第二集简介","vote_average":8.1,"runtime":25},{"season_number":1,"episode_number":1,"name":"第一集","overview":"第一集简介","vote_average":8.5,"runtime":24,"still_path":"/1.jpg"}]}`)
	}))
	defer server.Close()
	setTestProvider(t, api, "tmdb", "test", server.URL, true)
	root := t.TempDir()
	show := filepath.Join(root, "龙珠改 (2009)")
	season := filepath.Join(show, "Season 1")
	if err := os.MkdirAll(season, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(show, "tvshow.nfo"), `<tvshow><title>龙珠改</title><plot>整剧简介</plot><rating>7.5</rating><tmdbid>61709</tmdbid></tvshow>`)
	first := filepath.Join(season, "龙珠改.S01E01.strm")
	second := filepath.Join(season, "龙珠改.S01E02.strm")
	write(first, "https://example.org/1")
	write(second, "https://example.org/2")
	const sidecar = `<episodedetails><title>自定义标题</title><season>1</season><episode>2</episode><rating>9</rating></episodedetails>`
	write(nfoPath(second), sidecar)
	ctx := t.Context()
	off, on := false, true
	settings := model.LibraryScrapeSettings{Providers: []string{"tmdb"}, Language: "zh-CN", AutoOnScan: true, EpisodeImages: &off}
	lib := model.Library{Name: "番剧", Type: "anime", Enabled: true, Path: root, ScrapeSettings: &settings}
	if err := s.repo.Library.Create(ctx, &lib); err != nil {
		t.Fatal(err)
	}
	scanner := NewScannerService(s.cfg, s.log, s.repo, s.hub, nil, s)
	if _, err := scanner.ScanLibraryWithoutAutoScrape(ctx, lib.ID); err != nil {
		t.Fatal(err)
	}
	db := s.repo.DB.WithContext(ctx)
	row := func(path string) model.Media {
		t.Helper()
		var m model.Media
		if err := db.First(&m, "path = ?", path).Error; err != nil {
			t.Fatal(err)
		}
		return m
	}
	a, b := row(first), row(second)
	if a.ScrapeStatus != "matched" || a.TMDbID != 61709 || a.Overview != "整剧简介" || b.EpisodeTitle != "自定义标题" {
		t.Fatalf("unexpected import: %+v %+v", a, b)
	}
	if err := db.Model(&model.Media{}).Where("id = ?", a.ID).Updates(map[string]any{"duration_sec": 1234, "video_codec": "hevc", "width": 1920, "height": 1080}).Error; err != nil {
		t.Fatal(err)
	}
	enqueue := func(o ScrapeOptions, expected int) {
		t.Helper()
		if n, err := s.EnqueueLibrary(ctx, lib.ID, o); err != nil || n != expected {
			t.Fatalf("queued %d, expected %d, err %v", n, expected, err)
		}
	}
	auto := ScrapeOptions{automatic: true}
	if _, err := scanner.IngestPath(ctx, lib.ID, first); err != nil {
		t.Fatal(err)
	}
	enqueue(auto, 1)
	enqueue(auto, 0)
	tasks, err := s.repo.ScrapeTask.ClaimPending(ctx, 10)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("claim: %v %d", err, len(tasks))
	}
	for i := range tasks {
		task := &tasks[i]
		if task.Mode != ScrapeMissing || task.EpisodeImages {
			t.Fatalf("wrong task: %+v", task)
		}
		s.processScrapeTask(ctx, task)
		if task.Status != model.ScrapeTaskDone {
			t.Fatalf("task error: %s", task.Error)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("season requests = %d", requests.Load())
	}
	if _, err := scanner.ScanLibraryWithoutAutoScrape(ctx, lib.ID); err != nil {
		t.Fatal(err)
	}
	a, b = row(first), row(second)
	if a.EpisodeTitle != "第一集" || a.Overview != "第一集简介" || a.Rating != 8.5 || a.DurationSec != 1234 || a.VideoCodec != "hevc" || a.Width != 1920 || a.Height != 1080 || a.EpisodeStillURL != "" {
		t.Fatalf("first: %+v", a)
	}
	if b.EpisodeTitle != "自定义标题" || b.Overview != "第二集简介" || b.Rating != 9 || b.DurationSec != 1500 {
		t.Fatalf("second: %+v", b)
	}
	if data, err := os.ReadFile(nfoPath(second)); err != nil || string(data) != sidecar {
		t.Fatal("sidecar overwritten")
	}
	enqueue(ScrapeOptions{Mode: ScrapeMissing}, 0)
	settings.AutoFillMissing = &off
	settings.EpisodeImages = &on
	settings.PreferNFO = &off
	view, err := s.SaveLibraryScrapeSettings(ctx, lib.ID, settings, false, nil)
	if err != nil || *view.Settings.PreferNFO || *view.Settings.AutoFillMissing || !*view.Settings.EpisodeImages {
		t.Fatalf("settings %v %v", view, err)
	}
	enqueue(auto, 0)
	enqueue(ScrapeOptions{Mode: ScrapeMissing}, 2)
	tasks, err = s.repo.ScrapeTask.ClaimPending(ctx, 10)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("second claim: %v %d", err, len(tasks))
	}
	for i := range tasks {
		s.processScrapeTask(ctx, &tasks[i])
	}
	if row(first).EpisodeStillURL == "" {
		t.Fatal("per library artwork was not filled")
	}
	settings.AutoFillMissing = &on
	if _, err := s.SaveLibraryScrapeSettings(ctx, lib.ID, settings, false, nil); err != nil {
		t.Fatal(err)
	}
	// Missing still for episode two: repeated automatic scans must not spin.
	enqueue(auto, 0)
	enqueue(ScrapeOptions{Mode: ScrapeFull}, 2)
}

func TestFillPreservesExistingFields(t *testing.T) {
	m := &model.Media{Title: "我的电影", Overview: "编辑过的简介", Rating: 9, Year: 2010, DurationSec: 71, EpisodeTitle: "本地标题", EpisodeStillURL: "existing.jpg"}
	u := missingMovieFields(m, &Match{Title: "other", Overview: "other", Year: 2000, Rating: 6, PosterURL: "poster.jpg"})
	if len(u) != 1 || u["poster_url"] != "poster.jpg" {
		t.Fatalf("movie changes: %v", u)
	}
	u = missingEpisodeFields(m, &TMDbEpisodeDetails{Name: "other", Overview: "other", Rating: 6, Runtime: 80, StillURL: "other.jpg"}, &LocalMetadata{InheritedOverview: true, Overview: "整剧简介"}, ScrapeOptions{})
	if len(u) != 0 {
		t.Fatalf("episode changes: %v", u)
	}
}

func TestFillSeasonCacheIncludesSpecials(t *testing.T) {
	counts := []int{9, 26, 26, 25, 20, 35, 26}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var season int
		if _, err := fmt.Sscanf(r.URL.Path, "/tv/61709/season/%d", &season); err != nil || season < 0 || season >= len(counts) {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"episodes":[`)
		for i := 1; i <= counts[season]; i++ {
			if i > 1 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"episode_number":%d,"season_number":%d,"name":"%d-%d"}`, i, season, season, i)
		}
		fmt.Fprint(w, "]}")
	}))
	defer server.Close()
	cfg := &config.Config{}
	cfg.Secrets.TMDbAPIKey = "test"
	cfg.Secrets.TMDbAPIProxy = server.URL
	s := &ScraperService{tmdb: NewTMDbProvider(cfg, nil, nil), cache: NewRuntimeCacheService(cfg)}
	ctx := t.Context()
	var wg sync.WaitGroup
	for season, n := range counts {
		for i := 1; i <= n; i++ {
			wg.Go(func() {
				ep, err := s.seasonEpisode(ctx, 61709, season, i)
				if err != nil || ep == nil || ep.Name != fmt.Sprintf("%d-%d", season, i) {
					t.Errorf("season %d episode %d: %v %v", season, i, ep, err)
				}
			})
		}
	}
	wg.Wait()
	if _, err := s.seasonEpisode(ctx, 61709, 0, 10); err == nil {
		t.Error("unexpected special")
	}
	if requests.Load() != int32(len(counts)) {
		t.Errorf("got %d requests for 167 episodes", requests.Load())
	}
}

func TestFillNFOOptOut(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Movie.mkv")
	writeTestMovieNFO(t, nfoPath(path), "Custom", "2024", "12345")
	s := &ScannerService{}
	lib := &model.Library{Type: "movie", Path: root}
	if m := s.readLocalScanMetadata(lib, nil, path, 0, 0); m == nil || m.Title != "Custom" {
		t.Fatalf("default local metadata: %#v", m)
	}
	off := false
	lib.ScrapeSettings = &model.LibraryScrapeSettings{PreferNFO: &off}
	if m := s.readLocalScanMetadata(lib, nil, path, 0, 0); m != nil && m.HasNFO {
		t.Fatalf("disabled NFO imported: %#v", m)
	}
}
