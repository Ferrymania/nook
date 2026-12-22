package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
)

func TestScrapeSeriesBeforeEpisodes(t *testing.T) {
	var searches atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/tv":
			searches.Add(1)
			if q := r.URL.Query(); q.Get("query") != "信号" || q.Get("first_air_date_year") != "2016" {
				t.Errorf("expected series title and premiere year, got %q %q", q.Get("query"), q.Get("first_air_date_year"))
			}
			// Even a provider that ignores the filter must not confuse a remake
			// or an adjacent-year namesake with the exact premiere.
			fmt.Fprint(w, `{"results":[
				{"id":11,"name":"信号","first_air_date":"2017-01-01"},
				{"id":12,"name":"信号","first_air_date":"2016-01-01","poster_path":"/signal.jpg"},
				{"id":13,"name":"信号","first_air_date":"2024-01-01"}]}`)
		case "/tv/12":
			fmt.Fprint(w, `{"id":12,"name":"信号","first_air_date":"2016-01-01"}`)
		case "/tv/12/season/2/episode/1":
			fmt.Fprint(w, `{"name":"第二季首集","air_date":"2026-01-01"}`)
		case "/tv/12/season/2/episode/2":
			http.NotFound(w, r)
		case "/tv/12/season/1/episode/1":
			fmt.Fprint(w, `{"name":"第一季首集","air_date":"2016-01-01"}`)
		default:
			t.Errorf("unexpected TMDb request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	cfg := &config.Config{}
	cfg.Secrets.TMDbAPIKey, cfg.Secrets.TMDbAPIProxy = "test-key", upstream.URL
	cfg.Secrets.TMDbImageProxy = upstream.URL + "/images"
	log := zap.NewNop()
	repo := newMediaTestRepo(t)
	svc := NewScraperService(cfg, log, repo, NewTMDbProvider(cfg, log, nil), nil, nil, nil, NewHub(log))
	lib := model.Library{Name: "外语电视剧", Type: "tv", Path: "cloud://openlist/外语电视剧"}
	if err := repo.DB.Create(&lib).Error; err != nil {
		t.Fatal(err)
	}

	// Start with only S02 in the library. S01 arriving later shares the ID,
	// but fetches its own episode metadata.
	for _, tc := range []struct {
		season, number int
		title          string
	}{{2, 1, "第二季首集"}, {2, 2, ""}, {1, 1, "第一季首集"}} {
		m := model.Media{LibraryID: lib.ID, Title: "Signal", SeasonNum: tc.season, EpisodeNum: tc.number, ScrapeStatus: "pending",
			Path: fmt.Sprintf("%s/信号 (2016)/S%02d/Signal.2016.S%02dE%02d.1080p.H264.DDP.strm", lib.Path, tc.season, tc.season, tc.number)}
		if err := repo.DB.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
		if err := svc.EnrichOneWithOptions(t.Context(), &m, ScrapeOptions{Mode: ScrapeMissing}); err != nil {
			t.Fatal(err)
		}
		got, err := repo.Media.FindByID(t.Context(), m.ID)
		if err != nil || got == nil || got.ScrapeStatus != "matched" || got.TMDbID != 12 || got.Year != 2016 ||
			got.Title != "信号" || got.PosterURL == "" || got.EpisodeTitle != tc.title {
			t.Fatalf("S%02d: got %+v, err %v", tc.season, got, err)
		}
	}
	if searches.Load() != 1 {
		t.Fatalf("series searches = %d, want 1", searches.Load())
	}
}

func TestSeriesPremiereAndSeasonYearHints(t *testing.T) {
	for _, tc := range []struct {
		path           string
		premiere, hint int
	}{
		{"/tv/信号 (2016)/S02/Signal.2026.S02E01.strm", 2016, 2016},
		{"/tv/信号 (2016)/Season 2 (2026)/Signal.S02E01.strm", 2016, 2016},
		{"/tv/Signal.2016/Signal.S02E01.mkv", 2016, 2016},
		{`D:\tv\信号 (2016)\第二季\Signal.S02E01.mkv`, 2016, 2016},
		{"/tv/秘密森林/Season 2 (2020)/E01.mkv", 0, 2020},
		{"/tv/秘密森林/S02/Stranger.2020.S02E01.mkv", 0, 0},
	} {
		if got := seriesPremiereYearHint(tc.path); got != tc.premiere {
			t.Errorf("%s: premiere = %d, want %d", tc.path, got, tc.premiere)
		}
		if got := mediaYearHint(&model.Media{Path: tc.path, SeasonNum: 2, EpisodeNum: 1}); got != tc.hint {
			t.Errorf("%s: year hint = %d, want %d", tc.path, got, tc.hint)
		}
	}
}

func TestSeriesPremiereAmbiguity(t *testing.T) {
	candidates := []*Match{
		{Title: "信号", Year: 2015, TMDbID: 1, MediaType: "tv"},
		{Title: "信号", Year: 2017, TMDbID: 2, MediaType: "tv"},
		{Title: "信号", Year: 2016, TMDbID: 3, MediaType: "tv"},
		{Title: "信号", Year: 2016, TMDbID: 4, MediaType: "tv"},
	}
	var failure scrapeLookupFailure
	if got := uniqueAutomaticMetadataMatch("信号", 2016, "tv", candidates[:3], &failure); got == nil || got.TMDbID != 3 || failure.ambiguous {
		t.Fatalf("exact premiere should win even when listed last: %+v, %+v", got, failure)
	}
	if got := uniqueAutomaticMetadataMatch("信号", 2016, "tv", candidates, &failure); got != nil || !failure.ambiguous {
		t.Fatalf("same-year namesakes require manual selection: %+v, %+v", got, failure)
	}
}
