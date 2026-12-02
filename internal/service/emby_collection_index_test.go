package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
)

func TestEmbyCollectionBackfillStoresOneRelationshipPerMovie(t *testing.T) {
	e := newTestEmbyService(t)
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
	n, err := e.indexMovieCollectionBatch(t.Context(), "test-key")
	if err != nil || n != 3 || calls.Load() != 3 {
		t.Fatalf("first batch: n=%d calls=%d err=%v", n, calls.Load(), err)
	}
	n, err = e.indexMovieCollectionBatch(t.Context(), "test-key")
	if err != nil || n != 0 || calls.Load() != 3 {
		t.Fatalf("second batch: n=%d calls=%d err=%v", n, calls.Load(), err)
	}
	out, err := e.Items(t.Context(), ItemsParams{IncludeItemTypes: []string{"BoxSet"}})
	if err != nil || out["TotalRecordCount"] != int64(1) {
		t.Fatalf("collections %#v: %v", out, err)
	}
}
