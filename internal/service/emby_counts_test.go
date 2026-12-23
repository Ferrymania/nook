package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
)

func TestEmbyItemCountsConcurrentRefresh(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t).SetRuntimeCache(NewRuntimeCacheService(nil))
	ctx, db := t.Context(), e.repo.DB
	viewer := model.User{Username: "viewer", Role: "user"}
	if err := db.Create(&viewer).Error; err != nil {
		t.Fatal(err)
	}
	tv := model.Library{Name: "TV", Path: "/tv", Type: "tv", Enabled: true}
	if err := db.Create(&tv).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Media{LibraryID: tv.ID, Title: "Show", EpisodeNum: 1, Path: "/tv/Show/1.mkv"}).Error; err != nil {
		t.Fatal(err)
	}

	var total, aggregates, groups, collections atomic.Int32
	record := func(tx *gorm.DB) {
		if tx.DryRun { // GORM also runs the callback when building a subquery.
			return
		}
		total.Add(1)
		sql := tx.Statement.SQL.String()
		switch {
		case strings.Contains(sql, "movie_collections"):
			collections.Add(1)
			if strings.Contains(sql, "poster_url") || strings.Contains(sql, "ORDER BY") {
				t.Errorf("count fetched or sorted collection metadata")
			}
		case strings.Contains(sql, "AS movie_count") && strings.Contains(sql, "AS episode_count"):
			aggregates.Add(1)
		case strings.Contains(sql, "series_id"):
			groups.Add(1)
		}
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:count_queries", record); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:count_rows", record); err != nil {
		t.Fatal(err)
	}

	refresh := func() {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range 16 {
			wg.Go(func() {
				<-start
				if i%2 == 0 {
					folder, err := e.collectionsFolder(ctx, viewer.ID)
					if err != nil || folder["ChildCount"] != 0 {
						t.Errorf("folder = %v, err = %v", folder, err)
					}
					return
				}
				counts, err := e.ItemCounts(ctx, viewer.ID)
				if err != nil || counts["SeriesCount"] != 1 || counts["EpisodeCount"] != int64(1) || counts["BoxSetCount"] != 0 {
					t.Errorf("counts = %v, err = %v", counts, err)
					return
				}
				counts["SeriesCount"] = -1 // responses must not share a mutable map
			})
		}
		close(start)
		wg.Wait()
	}
	refresh()
	cold := total.Load()
	refresh()
	if cold != 4 || total.Load() != cold || aggregates.Load() != 1 || groups.Load() != 1 || collections.Load() != 1 {
		t.Fatalf("queries cold=%d warm=%d aggregate=%d groups=%d collections=%d", cold, total.Load()-cold, aggregates.Load(), groups.Load(), collections.Load())
	}
	t.Logf("16 concurrent counts/folder calls: %d cold queries, 0 warm queries", cold)
	e.cache.DeletePrefix(ctx, embyCollectionCountPrefix)
	refresh()
	if aggregates.Load() != 1 || groups.Load() != 1 || collections.Load() != 2 {
		t.Fatal("collection invalidation should only reload the collection count")
	}
	e.cache.DeletePrefix(ctx, "media:")
	refresh()
	if aggregates.Load() != 2 || groups.Load() != 2 || collections.Load() != 3 {
		t.Fatal("media invalidation should reload both counts")
	}
}

func TestEmbyItemCountsVisibilityAndCollections(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t).SetRuntimeCache(NewRuntimeCacheService(nil))
	ctx, db := t.Context(), e.repo.DB
	libs := []model.Library{
		{Name: "Films", Path: "/films", Type: "movie", Enabled: true},
		{Name: "TV", Path: "/tv", Type: "tv", Enabled: true},
	}
	if err := db.Create(&libs).Error; err != nil {
		t.Fatal(err)
	}
	film, tv := libs[0].ID, libs[1].ID
	users := []model.User{
		{Username: "admin", Role: "admin"},
		{Username: "viewer", Role: "user", AllowedLibraryIDs: fmt.Sprintf("[%q]", film)},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	admin, viewer := users[0].ID, users[1].ID
	items := []model.Media{
		{LibraryID: film, Path: "/films/a.mkv", TMDbID: 1, ContentRating: model.NewContentRating("PG", "US", "manual")},
		{LibraryID: film, Path: "/films/b.mkv", TMDbID: 2, ContentRating: model.NewContentRating("R", "US", "manual")},
		{LibraryID: film, Path: "/films/Show/Season 1/1.mkv", EpisodeNum: 1},
		{LibraryID: tv, Path: "/tv/Show/Season 1/1.mkv", EpisodeNum: 1},
		{LibraryID: tv, Path: "/tv/Show/Season 1/2.mkv", EpisodeNum: 2},
		{LibraryID: tv, Path: "/tv/Show/Season 2/1.mkv", SeasonNum: 2, EpisodeNum: 1},
		{LibraryID: tv, Path: "/tv/1.mkv", Title: "One", EpisodeNum: 1},
		{LibraryID: tv, Path: "/tv/2.mkv", OriginalName: "Two", EpisodeNum: 1},
		{LibraryID: tv, Path: "/tv/A/a.mkv", SeriesID: "linked", EpisodeNum: 1},
		{LibraryID: tv, Path: "/tv/B/b.mkv", SeriesID: "linked", EpisodeNum: 2},
		{LibraryID: tv, Path: "/tv/deleted.mkv", EpisodeNum: 3},
	}
	if err := db.Create(&items).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&items[10]).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]model.TMDbMovieCollection{{MovieID: 1, CollectionID: 9}, {MovieID: 2, CollectionID: 9}}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(ctx context.Context, uid string, all, movies, episodes int64, series, boxSets int) {
		t.Helper()
		counts, err := e.ItemCounts(ctx, uid)
		if err != nil || counts["ItemCount"] != all || counts["MovieCount"] != movies || counts["EpisodeCount"] != episodes || counts["SeriesCount"] != series || counts["BoxSetCount"] != boxSets {
			t.Fatalf("unexpected counts %v: %v", counts, err)
		}
		folder, err := e.collectionsFolder(ctx, uid)
		if err != nil || folder["ChildCount"] != boxSets {
			t.Fatalf("folder %v: %v", folder, err)
		}
	}
	check(ctx, admin, 10, 2, 7, 5, 1)
	check(ctx, viewer, 3, 2, 0, 1, 1)
	restricted := WithContentRatingPolicy(ctx, model.ContentRatingPolicy{MaxContentRatingLevel: 20, HideUnrated: true})
	check(restricted, viewer, 1, 1, 0, 0, 0)
	created, err := e.CreateCollection(ctx, admin, "Manual", nil)
	if err != nil {
		t.Fatal(err)
	}
	check(ctx, admin, 10, 2, 7, 5, 2)
	check(ctx, viewer, 3, 2, 0, 1, 1)
	id := created["Id"].(string)
	if err := e.ChangeCollectionMembers(ctx, admin, id, []string{items[0].ID}, false); err != nil {
		t.Fatal(err)
	}
	check(ctx, viewer, 3, 2, 0, 1, 2)
	check(restricted, viewer, 1, 1, 0, 0, 1)
	if err := e.DeleteCollection(ctx, admin, id); err != nil {
		t.Fatal(err)
	}
	check(ctx, viewer, 3, 2, 0, 1, 1)
	if err := db.Model(&users[1]).Update("allowed_library_ids", fmt.Sprintf("[%q]", tv)).Error; err != nil {
		t.Fatal(err)
	}
	e.InvalidateUserVisibility(ctx, viewer)
	check(ctx, viewer, 7, 0, 7, 4, 0)
}

func TestEmbyCountInvalidationDuringLoad(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t).SetRuntimeCache(NewRuntimeCacheService(nil))
	ctx := t.Context()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := cachedEmbyCount(ctx, e, embyCollectionCountPrefix, "", func(context.Context, embyVisibilityCacheEntry) (int, error) {
			close(entered)
			<-release
			return 1, nil
		})
		done <- err
	}()
	<-entered
	e.cache.DeletePrefix(ctx, "media:emby:")
	wantErr := errors.New("temporary failure")
	next, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := cachedEmbyCount(next, e, embyCollectionCountPrefix, "", func(context.Context, embyVisibilityCacheEntry) (int, error) { return 0, wantErr })
	close(release)
	if first := <-done; first != nil || !errors.Is(err, wantErr) {
		t.Fatalf("old load = %v, new load = %v", first, err)
	}
	got, err := cachedEmbyCount(ctx, e, embyCollectionCountPrefix, "", func(context.Context, embyVisibilityCacheEntry) (int, error) { return 2, nil })
	if err != nil || got != 2 {
		t.Fatalf("cached stale result or failed load: %d, %v", got, err)
	}
}
