package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
)

func TestEmbyCollectionBackfillStoresOneRelationshipPerMovie(t *testing.T) {
	e := newTestEmbyService(t).SetRuntimeCache(NewRuntimeCacheService(nil))
	lib := model.Library{Name: "Films", Path: "/films", Type: "movie"}
	if err := e.repo.DB.Create(&lib).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.repo.DB.Create(&[]model.Media{
		{LibraryID: lib.ID, Path: "/films/a.mkv", Title: "Film A", TMDbID: 9},
		{LibraryID: lib.ID, Path: "/films/a-4k.mkv", Title: "Film A", TMDbID: 9},
		{LibraryID: lib.ID, Path: "/films/b.mkv", Title: "Film B", TMDbID: 10},
		{LibraryID: lib.ID, Path: "/films/c.mkv", Title: "Film C", TMDbID: 11},
	}).Error; err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/movie/11" {
			fmt.Fprint(w, `{"belongs_to_collection":null}`)
			return
		}
		fmt.Fprint(w, `{"belongs_to_collection":{"id":7,"name":"Films","poster_path":"/example.jpg"}}`)
	}))
	defer server.Close()
	e.tmdb = NewTMDbProvider(&config.Config{Secrets: config.SecretsConfig{TMDbAPIKey: "test-key", TMDbAPIProxy: server.URL}}, e.log, nil)
	if count, err := e.collectionCount(t.Context(), ""); err != nil || count != 0 {
		t.Fatalf("before indexing: count=%d err=%v", count, err)
	}
	n, err := e.indexMovieCollectionPage(t.Context(), "test-key", nil)
	if err != nil || n != 3 || calls.Load() != 3 {
		t.Fatalf("first batch: n=%d calls=%d err=%v", n, calls.Load(), err)
	}
	if count, err := e.collectionCount(t.Context(), ""); err != nil || count != 1 {
		t.Fatalf("after indexing: count=%d err=%v", count, err)
	}
	n, err = e.indexMovieCollectionPage(t.Context(), "test-key", nil)
	if err != nil || n != 0 || calls.Load() != 3 {
		t.Fatalf("second batch: n=%d calls=%d err=%v", n, calls.Load(), err)
	}
	out, err := e.Items(t.Context(), ItemsParams{IncludeItemTypes: []string{"BoxSet"}})
	if err != nil || out["TotalRecordCount"] != int64(1) {
		t.Fatalf("collections %#v: %v", out, err)
	}
}

func TestCatalogueIndexCollectionRetryKeepsMembership(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := newTestEmbyService(t)
	db := e.repo.DB
	lib := model.Library{Name: "Films", Path: "/films", Type: "movie", Enabled: true}
	if err := db.Create(&lib).Error; err != nil {
		t.Fatal(err)
	}
	m := model.Media{Title: "Film", LibraryID: lib.ID, Path: "/films/film.mkv", TMDbID: 7}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/movie/7" {
			t.Errorf("unexpected lookup %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"belongs_to_collection":{"id":3,"name":"New"}}`)
	}))
	defer server.Close()
	e.tmdb = NewTMDbProvider(&config.Config{Secrets: config.SecretsConfig{TMDbAPIKey: "key", TMDbAPIProxy: server.URL}}, e.log, nil)
	checked := time.Now().Add(-31 * 24 * time.Hour)
	if err := saveTMDbMovieCollection(ctx, db, e.tmdb, 7, tmdbCollectionReference{ID: 2, Name: "Old"}, checked); err != nil {
		t.Fatal(err)
	}
	if err := e.saveWorkPeople(ctx, model.EmbyWorkPeople{SourceKey: embyMediaPeopleCacheKey(&m), People: []map[string]any{{"Name": "Actor"}}, CheckedAt: checked, RefreshAt: checked}, false); err != nil {
		t.Fatal(err)
	}
	e.catalogue.enqueue([]string{m.ID}, false)
	if _, err := e.runCatalogueJobs(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	var ref model.TMDbMovieCollection
	if err := db.First(&ref, 7).Error; err != nil || ref.CollectionID != 2 || time.Until(ref.RefreshAt) < 59*time.Minute {
		t.Fatalf("known membership: %#v %v", ref, err)
	}
	due, err := e.runCatalogueJobs(ctx, time.Now())
	if err != nil || due.Before(ref.RefreshAt) || calls.Load() != 1 {
		t.Fatalf("collection retry scheduled for %v: %v", due, err)
	}
	if err := db.Model(&ref).Update("refresh_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := e.runCatalogueJobs(ctx, due); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&ref, 7).Error; err != nil || ref.CollectionID != 3 || calls.Load() != 2 {
		t.Fatalf("retried membership: %#v %v", ref, err)
	}
}
