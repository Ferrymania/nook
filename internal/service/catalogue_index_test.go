package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
)

func TestCatalogueIndexScanSeasonAndRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := newTestEmbyService(t)
	db := e.repo.DB
	lib := model.Library{Name: "TV", Path: "/shows", Type: "tv", Enabled: true}
	if err := db.Create(&lib).Error; err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var unavailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tv/21/aggregate_credits" {
			t.Errorf("unexpected lookup %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		n := calls.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"cast":[{"id":123,"name":"Actor %d"}]}`, n)
	}))
	defer server.Close()
	e.tmdb = NewTMDbProvider(&config.Config{Secrets: config.SecretsConfig{TMDbAPIKey: "test-key", TMDbAPIProxy: server.URL}}, e.log, nil)
	scanner := NewScannerService(e.cfg, e.log, e.repo, NewHub(e.log), nil, nil)
	scanner.onCatalogueChange = e.catalogue.enqueue
	scan := func(season int, eps ...int) {
		t.Helper()
		result := &ScanResult{LibraryID: lib.ID}
		batch := newLocalMediaWriteBatch(scanner, ctx, result, 100)
		for _, ep := range eps {
			id := fmt.Sprintf("s%de%d", season, ep)
			m := &model.Media{Base: model.Base{ID: id}, LibraryID: lib.ID, Title: "Show", Path: "/shows/" + id + ".mkv", TMDbID: 21, SeasonNum: season, EpisodeNum: ep}
			scanner.writeLocalScanMedia(localScanWriteInput{ctx: ctx, path: m.Path, media: m, isNewMedia: true, writeBatch: batch, res: result})
		}
		batch.Flush()
		if result.Added != len(eps) {
			t.Fatalf("scan added %d of %d", result.Added, len(eps))
		}
	}
	run := func(service *EmbyService, want int32) {
		t.Helper()
		if _, err := service.runCatalogueJobs(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		if n := calls.Load(); n != want {
			t.Fatalf("TMDB requests = %d, want %d", n, want)
		}
	}
	scan(1, 1, 2)
	run(e, 1)
	scan(1, 3)
	run(e, 1)
	if err := db.Model(&model.EmbyWorkPeople{}).Where("source_key = ?", "tmdb:21:tv").Update("refresh_at", time.Now().Add(-365*24*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := e.indexCataloguePage(ctx, catalogueIndexScope{}); err != nil || n != 0 {
		t.Fatalf("stable catalogue revisited: n=%d err=%v", n, err)
	}
	scan(2, 1, 2)
	run(e, 2)
	scan(2, 3)
	run(e, 2)
	e.catalogue.enqueue([]string{"s2e1", "s2e2"}, true)
	e.catalogue.enqueue([]string{"s2e1"}, false)
	unavailable.Store(true)
	run(e, 3)
	due, err := e.runCatalogueJobs(ctx, time.Now())
	if err != nil || time.Until(due) < 59*time.Minute {
		t.Fatalf("expected a delayed retry, got %v: %v", due, err)
	}
	fresh := NewEmbyService(e.cfg, e.log, e.repo).SetTMDbProvider(e.tmdb)
	var episode model.Media
	if err := db.First(&episode, "id = ?", "s2e1").Error; err != nil {
		t.Fatal(err)
	}
	if people := fresh.resolveMediaPeople(ctx, &episode); len(people) != 1 || people[0]["Name"] != "Actor 2" {
		t.Fatalf("last good credits: %#v", people)
	}
	if next, err := fresh.runCatalogueJobs(ctx, due); err != nil || !next.IsZero() || calls.Load() != 3 {
		t.Fatalf("new process inherited a queued request: %v calls=%d err=%v", next, calls.Load(), err)
	}
	unavailable.Store(false)
	if _, err := e.runCatalogueJobs(ctx, due); err != nil || calls.Load() != 4 {
		t.Fatalf("in-memory retry calls=%d err=%v", calls.Load(), err)
	}
	if people := fresh.resolveMediaPeople(ctx, &episode); len(people) != 1 || people[0]["Name"] != "Actor 4" {
		t.Fatalf("refreshed credits: %#v", people)
	}
	// The third season fails before restart. Its credits remain eligible for
	// catalogue backfill after the stored provider cooldown.
	scan(3, 1)
	unavailable.Store(true)
	run(e, 5)
	if n, err := fresh.indexCataloguePage(ctx, catalogueIndexScope{}); err != nil || n != 0 {
		t.Fatalf("retried during provider cooldown: n=%d err=%v", n, err)
	}
	if err := db.Model(&model.EmbyWorkPeople{}).Where("source_key = ?", "tmdb:21:tv").Update("refresh_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	unavailable.Store(false)
	if n, err := fresh.indexCataloguePage(ctx, catalogueIndexScope{}); err != nil || n != 1 || calls.Load() != 6 {
		t.Fatalf("startup backfill: n=%d calls=%d err=%v", n, calls.Load(), err)
	}

}

func TestCatalogueIndexTargetedMovieUsesScrapedCollection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := newTestEmbyService(t)
	db := e.repo.DB
	lib := model.Library{Name: "Films", Path: "/films", Type: "movie", Enabled: true}
	if err := db.Create(&lib).Error; err != nil {
		t.Fatal(err)
	}
	for _, m := range []model.Media{
		{Base: model.Base{ID: "found"}, Path: "/films/found.mkv", LibraryID: lib.ID, Title: "Movie", TMDbID: 7},
		{Base: model.Base{ID: "edition"}, Path: "/films/edition.mkv", LibraryID: lib.ID, Title: "Movie", TMDbID: 7},
		{Base: model.Base{ID: "other"}, Path: "/films/other.mkv", LibraryID: lib.ID, Title: "Other", TMDbID: 8},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/movie/7/credits" {
			t.Errorf("unexpected lookup %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		fmt.Fprint(w, `{"cast":[{"id":7,"name":"Actor"}]}`)
	}))
	defer server.Close()
	e.tmdb = NewTMDbProvider(&config.Config{Secrets: config.SecretsConfig{TMDbAPIKey: "test-key", TMDbAPIProxy: server.URL}}, e.log, nil)
	if err := saveTMDbMovieCollection(ctx, db, e.tmdb, 7, tmdbCollectionReference{ID: 2, Name: "Saga"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.catalogue.enqueue([]string{"found", "edition"}, false)
	if _, err := e.runCatalogueJobs(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.EmbyWorkPeople{}).Where("source_key = ?", "tmdb:7:movie").Update("refresh_at", time.Now().Add(-365*24*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := e.indexCataloguePage(ctx, catalogueIndexScope{ids: []string{"found", "edition"}}); err != nil || n != 0 || calls.Load() != 1 {
		t.Fatalf("known movie repeated: work=%d calls=%d err=%v", n, calls.Load(), err)
	}
	e.catalogue.enqueue([]string{"found"}, true)
	if _, err := e.runCatalogueJobs(ctx, time.Now()); err != nil || calls.Load() != 2 {
		t.Fatalf("manual refresh calls=%d err=%v", calls.Load(), err)
	}
}

func TestCatalogueIndexQueueCoalescesConcurrentNotifications(t *testing.T) {
	t.Parallel()
	q := catalogueIndexQueue{wake: make(chan struct{}, 1)}
	ids := make([]string, 2*catalogueIndexBatchSize+1)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	var workers sync.WaitGroup
	for i := range 8 {
		workers.Go(func() { q.enqueue(ids, i%2 == 0) })
	}
	workers.Wait()
	seen := make(map[string]bool)
	for {
		jobs, _ := q.take(time.Now())
		if len(jobs) == 0 {
			break
		}
		if len(jobs) > catalogueIndexBatchSize {
			t.Fatalf("batch too large: %d", len(jobs))
		}
		for _, job := range jobs {
			if seen[job.id] || job.forcedAt.IsZero() {
				t.Fatalf("duplicate or downgraded request: %#v", job)
			}
			seen[job.id] = true
		}
	}
	if len(seen) != len(ids) {
		t.Fatalf("processed %d of %d", len(seen), len(ids))
	}

	// A failed batch can be put back after another producer requested a newer refresh.
	q.enqueue([]string{"film"}, true)
	old, _ := q.take(time.Now())
	q.retry("film", true)
	q.retry("film", false)
	q.enqueue([]string{"film"}, true)
	q.restore(old)
	jobs, due := q.take(time.Now())
	if len(jobs) != 1 || jobs[0].forcedAt.Before(old[0].forcedAt) || time.Until(due) < 59*time.Minute {
		t.Fatalf("restored batch %#v, retry deadline %v", jobs, due)
	}
	jobs, next := q.take(due)
	if len(jobs) != 1 || jobs[0].forcedAt.IsZero() || !next.IsZero() {
		t.Fatalf("expected a single forced retry, got %#v due %v", jobs, next)
	}
}
