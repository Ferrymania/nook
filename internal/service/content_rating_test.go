package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
	"go.uber.org/zap"
)

func TestContentRatingNFORoundTripAndEpisodeOverride(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Show.S01E01.strm")
	if err := os.WriteFile(path, []byte("https://example.test/video"), 0600); err != nil {
		t.Fatal(err)
	}
	m := model.Media{Path: path, Title: "Show", SeasonNum: 1, EpisodeNum: 1, ContentRating: model.NewContentRating("TV-14", "US", "manual")}
	if _, err := WriteMediaNFO(&m); err != nil {
		t.Fatal(err)
	}
	local, err := ReadLocalMetadata(path, root, true)
	if err != nil || local == nil || local.OfficialRating != "TV-14" || local.ContentRatingLevel != 35 {
		t.Fatalf("round trip: %#v %v", local, err)
	}
	dst := &LocalMetadata{ContentRating: model.NewContentRating("TV-PG", "US", "nfo")}
	mergeEpisodeMetadata(dst, local, &nfoDocument{})
	if dst.OfficialRating != "TV-14" {
		t.Fatal("episode certificate did not override show")
	}
}

func TestContentRatingFiltersCountsCachesAndDirectPlayback(t *testing.T) {
	e := newTestEmbyService(t)
	ctx := t.Context()
	repo := e.repo
	lib := model.Library{Name: "Movies", Path: "/media", Type: "movie"}
	if err := repo.Library.Create(ctx, &lib); err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "viewer", PasswordHash: "x", IsActive: true, PlaybackSettings: `{"content_rating_limit":"PG-13"}`}
	if err := repo.User.Create(ctx, &u); err != nil {
		t.Fatal(err)
	}
	for i, rating := range []string{"G", "PG-13", "R", "TV-14", ""} {
		m := model.Media{Base: model.Base{ID: fmt.Sprintf("rating-%d", i)}, LibraryID: lib.ID, Title: fmt.Sprintf("Movie %d", i), Path: fmt.Sprintf("/media/%d.mkv", i)}
		if rating != "" {
			m.ContentRating = model.NewContentRating(rating, "US", "manual")
		}
		if err := repo.DB.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, rating := range []model.ContentRating{
		model.NewContentRating("18", "IE", "tmdb"),
		model.NewContentRating("PG13", "SG", "tmdb"),
	} {
		m := model.Media{Base: model.Base{ID: fmt.Sprintf("regional-%d", i)}, Title: "Regional Movie", Path: fmt.Sprintf("/media/regional-%d.mkv", i), LibraryID: lib.ID, ContentRating: rating}
		if err := repo.DB.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	media := NewMediaService(&config.Config{}, zap.NewNop(), repo).SetRuntimeCache(NewRuntimeCacheService(&config.Config{}))
	for _, limit := range []string{"PG-13", "R", "PG-13"} {
		if err := repo.DB.Model(&u).Update("playback_settings", fmt.Sprintf(`{"content_rating_limit":%q,"hide_unrated":true}`, limit)).Error; err != nil {
			t.Fatal(err)
		}
		e.InvalidateUserVisibility(ctx, u.ID)
		v := UserDefaultMediaVisibility(ctx, repo, u.ID)
		want := int64(3)
		if limit == "R" {
			want = 5
		}
		rows, total, err := media.ListMediaVisible(ctx, lib.ID, 1, 1, v)
		if err != nil || total != want || len(rows) != 1 {
			t.Fatalf("list %s count=%d rows=%d err=%v", limit, total, len(rows), err)
		}
		rows, total, err = media.SearchMediaVisiblePage(ctx, "Movie", 1, 1, v)
		if err != nil || total != want || len(rows) != 1 {
			t.Fatalf("search count=%d err=%v", total, err)
		}
		counts, err := media.CountLibrariesCached(ctx, []string{lib.ID}, mediaFilterFromVisibility(v))
		if err != nil || counts[lib.ID] != want {
			t.Fatalf("counts=%v err=%v", counts, err)
		}
		for _, id := range []string{"regional-0", "rating-2"} {
			if id == "rating-2" && limit == "R" {
				continue
			}
			item, err := e.Item(ctx, id, u.ID)
			if err != nil || item != nil {
				t.Fatalf("blocked detail %s=%v err=%v", id, item, err)
			}
			playback, err := e.PlaybackInfo(ctx, id, u.ID)
			if err != nil || playback != nil {
				t.Fatalf("blocked playback %s=%v err=%v", id, playback, err)
			}
		}
	}
	// An Irish adult certificate must still exceed PG-13 when unknown ratings are allowed.
	if err := repo.DB.Model(&u).Update("playback_settings", `{"content_rating_limit":"PG-13","hide_unrated":false}`).Error; err != nil {
		t.Fatal(err)
	}
	e.InvalidateUserVisibility(ctx, u.ID)
	v := UserDefaultMediaVisibility(ctx, repo, u.ID)
	_, total, err := media.ListMediaVisible(ctx, lib.ID, 1, 1, v)
	if err != nil || total != 4 {
		t.Fatalf("PG-13 including unrated: total=%d err=%v", total, err)
	}
	if playback, err := e.PlaybackInfo(ctx, "regional-0", u.ID); err != nil || playback != nil {
		t.Fatalf("Irish 18 playable with a PG-13 limit: %v, %v", playback, err)
	}
}

func TestContentRatingCollectedByNormalScrapeQueue(t *testing.T) {
	s, api := newLibraryScrapeEnv(t)
	ctx := t.Context()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/tv/123" && !strings.Contains(r.URL.Query().Get("append_to_response"), "content_ratings") {
			t.Error("normal scrape did not request content ratings")
		}
		fmt.Fprint(w, `{"id":123,"name":"Original","overview":"Keep this","content_ratings":{"results":[{"iso_3166_1":"US","rating":"TV-14"}]}}`)
	}))
	defer server.Close()
	setTestProvider(t, api, "tmdb", "key", server.URL, true)
	prefs := libraryScrapeSettings(nil)
	prefs.DelayMinMS = 0
	prefs.DelayMaxMS = 0
	lib := model.Library{Name: "Show", Path: t.TempDir(), Type: "tv", ScrapeSettings: &prefs}
	if err := s.repo.Library.Create(ctx, &lib); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for i := 1; i <= 3; i++ {
		m := model.Media{LibraryID: lib.ID, Title: "Original", Overview: "Keep this", Path: fmt.Sprintf("cloud://test/Original {tmdb-123}/Season 1/Original.S01E%02d.strm", i), SeasonNum: 1, EpisodeNum: i, TMDbID: 123, ScrapeStatus: "matched", DurationSec: 1234, SizeBytes: 5678}
		if i == 3 {
			m.ContentRating = model.NewContentRating("TV-MA", "US", "manual")
		}
		if err := s.repo.DB.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	n, err := s.EnqueueLibrary(ctx, lib.ID, ScrapeOptions{IncludeMatched: true})
	if err != nil || n != 3 {
		t.Fatalf("normal scrape enqueued=%d err=%v", n, err)
	}
	var tasks []model.ScrapeTask
	if err = s.repo.DB.Find(&tasks).Error; err != nil {
		t.Fatal(err)
	}
	for i := range tasks {
		s.processScrapeTask(ctx, &tasks[i])
		if tasks[i].Status != model.ScrapeTaskDone {
			t.Fatalf("ordinary scrape failed: %+v", tasks[i])
		}
	}
	for i, id := range ids {
		m, err := s.repo.Media.FindByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		want := "TV-14"
		if i == 2 {
			want = "TV-MA"
		}
		if m.OfficialRating != want || m.Title != "Original" || m.Overview != "Keep this" || m.DurationSec != 1234 || m.SizeBytes != 5678 || m.ScrapeStatus != "matched" {
			t.Fatalf("normal scrape did not preserve fields or collect certificate: %+v", m)
		}
	}
}

func TestContentRatingTMDbAppendsAndPreservesCountry(t *testing.T) {
	s, api := newLibraryScrapeEnv(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(r.URL.Query().Get("append_to_response"), "release_dates") {
			t.Error("certificate not requested")
		}
		fmt.Fprint(w, `{"id":5,"title":"Movie","release_dates":{"results":[{"iso_3166_1":"GB","release_dates":[{"certification":"15"}]},{"iso_3166_1":"US","release_dates":[{"certification":"PG-13"}]}]}}`)
	}))
	defer server.Close()
	setTestProvider(t, api, "tmdb", "key", server.URL, true)
	m, err := s.tmdb.GetMovieMatch(t.Context(), 5)
	if err != nil || m == nil || m.OfficialRating != "PG-13" || m.RatingCountry != "US" || m.ContentRatingLevel != 30 {
		t.Fatalf("match=%+v err=%v", m, err)
	}
	raw, _ := json.Marshal(m)
	if !strings.Contains(string(raw), "official_rating") {
		t.Fatal("certificate missing from JSON")
	}
}

func TestContentRatingUnknownVersusFailureAndManualPrecedence(t *testing.T) {
	s, api := newLibraryScrapeEnv(t)
	ctx := t.Context()
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if fail {
			fmt.Fprint(w, `{"id":123,"title":"Movie","release_dates":{"success":false,"status_code":11}}`)
		} else {
			fmt.Fprint(w, `{"id":123,"title":"Movie","release_dates":{"results":[]}}`)
		}
	}))
	defer server.Close()
	setTestProvider(t, api, "tmdb", "key", server.URL, true)
	prefs := libraryScrapeSettings(nil)
	prefs.DelayMinMS = 0
	prefs.DelayMaxMS = 0
	lib := model.Library{Name: "Movie", Path: t.TempDir(), Type: "movie", ScrapeSettings: &prefs}
	if err := s.repo.Library.Create(ctx, &lib); err != nil {
		t.Fatal(err)
	}
	m := model.Media{LibraryID: lib.ID, Title: "Movie", Path: "cloud://test/Movie/movie.strm", TMDbID: 123, ContentRating: model.NewContentRating("R", "US", "tmdb")}
	if err := s.repo.DB.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	opts := ScrapeOptions{DeferEpisodeDetails: true}
	fail = true
	if err := s.EnrichOneWithOptions(ctx, &m, opts); err != nil {
		t.Fatal(err)
	}
	got, _ := s.repo.Media.FindByID(ctx, m.ID)
	if got.OfficialRating != "R" {
		t.Fatal("failure cleared old certificate")
	}
	fail = false
	if err := s.EnrichOneWithOptions(ctx, &m, opts); err != nil {
		t.Fatal(err)
	}
	got, _ = s.repo.Media.FindByID(ctx, m.ID)
	if got.OfficialRating != "" || got.ContentRatingCheckedAt == nil {
		t.Fatal("successful unknown must be marked as queried")
	}
	editor := NewMediaService(&config.Config{}, zap.NewNop(), s.repo)
	manual := "PG"
	country := "US"
	got, err := editor.UpdateMetadata(ctx, m.ID, MediaMetadataUpdate{OfficialRating: &manual, RatingCountry: &country})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.EnrichOneWithOptions(ctx, got, opts); err != nil {
		t.Fatal(err)
	}
	got, _ = s.repo.Media.FindByID(ctx, m.ID)
	if got.OfficialRating != "PG" || got.ContentRatingSource != "manual" || got.ContentRatingLevel != 20 {
		t.Fatalf("manual certificate overwritten: %+v", got)
	}
	// A partial API edit that changes the country and identity together is still
	// an explicit manual certificate edit, even when the raw label is unchanged.
	if err := s.repo.DB.Model(&model.Media{}).Where("id = ?", m.ID).Updates(contentRatingUpdates(model.NewContentRating("PG", "US", "tmdb"))).Error; err != nil {
		t.Fatal(err)
	}
	changedID, changedCountry := 456, "GB"
	got, err = editor.UpdateMetadata(ctx, m.ID, MediaMetadataUpdate{TMDbID: &changedID, RatingCountry: &changedCountry})
	if err != nil || got == nil || got.OfficialRating != "PG" || got.RatingCountry != "GB" || got.ContentRatingSource != "manual" {
		t.Fatalf("explicit country edit lost during rematch: %+v, %v", got, err)
	}
}

func TestContentRatingEmbyCacheSeparatesInflightPreferenceChanges(t *testing.T) {
	e := newTestEmbyService(t).SetRuntimeCache(NewRuntimeCacheService(nil))
	lib := model.Library{Name: "Cache", Path: "/media/cache", Type: "movie"}
	if err := e.repo.Library.Create(t.Context(), &lib); err != nil {
		t.Fatal(err)
	}
	for i, raw := range []string{"G", "R"} {
		media := model.Media{LibraryID: lib.ID, Title: fmt.Sprintf("Cached movie %d", i), Path: fmt.Sprintf("/media/cache/%d.mkv", i), ContentRating: model.NewContentRating(raw, "US", "tmdb")}
		if err := e.repo.DB.Create(&media).Error; err != nil {
			t.Fatal(err)
		}
	}
	oldCtx := WithContentRatingPolicy(t.Context(), model.ContentRatingPolicy{})
	newCtx := WithContentRatingPolicy(t.Context(), model.ContentRatingPolicy{MaxContentRatingLevel: 30, HideUnrated: true})
	params := ItemsParams{UserID: "viewer", ParentID: lib.ID, Limit: 20, IncludeItemTypes: []string{"Movie"}}
	// The same authenticated user can have an old request in flight while a new
	// request already uses the saved stricter preference. Neither cache can win
	// over the other request's policy, in either order.
	for _, test := range []struct {
		restricted bool
		count      int
	}{{false, 2}, {true, 1}, {false, 2}, {true, 1}} {
		ctx := oldCtx
		if test.restricted {
			ctx = newCtx
		}
		body, err := e.Items(ctx, params)
		if err != nil || embyTestPayloadInt(body, "TotalRecordCount") != test.count {
			t.Fatalf("restricted=%v response=%v error=%v", test.restricted, body, err)
		}
	}
}

func TestContentRatingVirtualSeriesCacheDoesNotLoseOtherUsersEpisodes(t *testing.T) {
	e := newTestEmbyService(t)
	lib := model.Library{Name: "Series", Path: "/media/series", Type: "tv"}
	if err := e.repo.Library.Create(t.Context(), &lib); err != nil {
		t.Fatal(err)
	}
	for i, raw := range []string{"TV-PG", "TV-MA"} {
		m := model.Media{LibraryID: lib.ID, Title: "Show", Path: fmt.Sprintf("/media/series/Show/S01E%02d.strm", i+1), SeasonNum: 1, EpisodeNum: i + 1, ContentRating: model.NewContentRating(raw, "US", "tmdb")}
		if err := e.repo.DB.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	id := stableEmbyID(embyVirtualSeriesPrefix, lib.ID, "Show")
	for _, restricted := range []bool{false, true, false} {
		policy := model.ContentRatingPolicy{}
		want := 2
		if restricted {
			policy.MaxContentRatingLevel = 30
			want = 1
		}
		body, err := e.Item(WithContentRatingPolicy(t.Context(), policy), id, "viewer")
		if err != nil || body == nil || embyTestPayloadInt(body, "RecursiveItemCount") != want {
			t.Fatalf("restricted=%v body=%v err=%v", restricted, body, err)
		}
	}
}

func embyTestPayloadInt(item map[string]any, key string) int {
	switch value := item[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}

func TestContentRatingRegionalSelection(t *testing.T) {
	results := []map[string]string{
		{"iso_3166_1": "US", "rating": "NR"},
		{"iso_3166_1": "IE", "rating": "18"},
		{"iso_3166_1": "HK", "rating": "IIA"},
		{"iso_3166_1": "HK", "rating": "III"},
	}
	check := func(countries []string, wantCountry, wantRating string) {
		t.Helper()
		var c tmdbCertificates
		data, err := json.Marshal(map[string]any{"content_ratings": map[string]any{"results": results}})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatal(err)
		}
		got := c.rating(countries)
		if got.OfficialRating != wantRating || got.RatingCountry != wantCountry {
			t.Fatalf("got %s %s, want %s %s", got.RatingCountry, got.OfficialRating, wantCountry, wantRating)
		}
	}
	check([]string{"IE"}, "IE", "18")
	check(nil, "HK", "III")
	results[1], results[3] = results[3], results[1]
	check(nil, "HK", "III")
	results = append(results, map[string]string{"iso_3166_1": "US", "rating": "R"})
	check([]string{"IE"}, "US", "R")
}

func TestContentRatingRefreshLegacyLibrary(t *testing.T) {
	s, api := newLibraryScrapeEnv(t)
	ctx := t.Context()
	db := s.repo.DB
	movies := model.Library{Name: "Films", Type: "movie"}
	shows := model.Library{Name: "Shows", Type: "tv"}
	for _, lib := range []*model.Library{&movies, &shows} {
		if err := db.Create(lib).Error; err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().UTC().Add(-14 * 24 * time.Hour)
	ireland := model.NewContentRating("18", "IE", "tmdb")
	ireland.ContentRatingCheckedAt = &old
	unrated := model.NewContentRating("NR", "US", "tmdb")
	unrated.ContentRatingCheckedAt = &old
	add := func(lib model.Library, tmdbID int, name string, rating model.ContentRating) string {
		t.Helper()
		m := model.Media{Title: name, Path: "/" + name + ".mkv", LibraryID: lib.ID, TMDbID: tmdbID, ContentRating: rating}
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	film := add(movies, 21, "Film", ireland)
	otherVersion := add(movies, 21, "Film 4K", model.ContentRating{})
	ep1 := add(shows, 21, "Show.S01E01", model.ContentRating{})
	ep2 := add(shows, 21, "Show.S01E02", unrated)
	nfo := add(shows, 21, "Show.S01E03", model.NewContentRating("G", "US", "nfo"))
	edit := add(movies, 21, "Manual edit during lookup", model.ContentRating{})
	empty := add(movies, 22, "Unknown", model.ContentRating{})
	keep := add(movies, 22, "Existing fallback", ireland)
	knownNR := add(movies, 22, "Explicit NR", unrated)
	failed := add(movies, 23, "Offline", ireland)
	series := model.Series{LibraryID: shows.ID, Title: "Show", TMDbID: 21}
	if err := db.Create(&series).Error; err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	requests := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/movie/21":
			if err := db.Model(&model.Media{}).Where("id = ?", edit).Updates(contentRatingUpdates(model.NewContentRating("PG", "US", "manual"))).Error; err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"R"}]}]}}`)
		case "/tv/21":
			fmt.Fprint(w, `{"origin_country":["KR"],"content_ratings":{"results":[{"iso_3166_1":"US","rating":"NR"},{"iso_3166_1":"KR","rating":"15"}]}}`)
		case "/movie/22":
			fmt.Fprint(w, `{"release_dates":{"results":[]}}`)
		case "/movie/23":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	setTestProvider(t, api, "tmdb", "test", server.URL, true)
	for i := 0; i < 2; i++ {
		if err := s.refreshDueContentRatings(ctx); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if requests["/movie/21"] != 1 || requests["/tv/21"] != 1 || requests["/movie/22"] != 1 || requests["/movie/23"] != 2 {
		t.Fatalf("requests %v", requests)
	}
	for id, want := range map[string]string{film: "R", otherVersion: "R", ep1: "15", ep2: "15", nfo: "G", edit: "PG", empty: "", keep: "18", knownNR: "NR", failed: "18"} {
		row, err := s.repo.Media.FindByID(ctx, id)
		if err != nil || row == nil || row.OfficialRating != want || row.ContentRatingCheckedAt == nil {
			t.Fatalf("media %s want %q, got %+v, err %v", id, want, row, err)
		}
		if id == failed && row.ContentRatingCheckedAt.After(old.Add(time.Second)) {
			t.Fatal("failure treated as a completed check")
		}
	}
	got, err := s.repo.Series.FindByID(ctx, series.ID)
	if err != nil || got == nil || got.ContentRatingLevel != 40 || got.RatingCountry != "KR" {
		t.Fatalf("series=%+v err=%v", got, err)
	}
}
