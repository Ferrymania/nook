package service

import (
	"slices"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestMediaCacheRefreshIsScopedToChangedLibraries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cache := NewRuntimeCacheService(nil)
	s := NewMediaService(nil, zap.NewNop(), nil).SetRuntimeCache(cache)
	e := NewEmbyService(nil, zap.NewNop(), nil).SetRuntimeCache(cache)
	filter := repository.MediaQueryFilter{}
	keys := func(id string) []string {
		return []string{
			s.mediaListCacheKey(id, []string{id}, 1, 10, filter),
			s.groupedItemsCacheKey(id, []string{id}, filter),
			s.libraryRowsCacheKey(id, MediaVisibility{}),
			s.libraryCardsObjectKey(id, MediaVisibility{}),
			s.libraryPreviewCacheKey([]model.Library{{Base: model.Base{ID: id}}}, 2, filter, false),
			e.embyLatestCacheKey(ctx, "", id, 10),
			e.embyItemsCacheKey(ctx, "series-items-v1", ItemsParams{ParentID: id}),
		}
	}
	changed, kept := keys("a"), keys("ab")
	global := e.embyLatestCacheKey(ctx, "", "", 10)
	countGeneration := cache.prefixGeneration(embyMediaCountPrefix)
	for _, key := range slices.Concat(changed, kept, []string{global, "stats:snapshot"}) {
		cache.SetJSON(ctx, key, "cached", time.Minute)
		cache.SetObject(key, "cached", time.Minute)
	}
	cache.invalidateLibraryMedia("a", "other")
	for _, key := range slices.Concat(changed, []string{global, "stats:snapshot"}) {
		var v string
		_, hit := cache.GetObject(key)
		if hit || cache.GetJSON(ctx, key, &v) {
			t.Fatalf("stale entry %s survived invalidation", key)
		}
	}
	if !slices.Equal(kept, keys("ab")) {
		t.Fatal("unrelated library generation changed")
	}
	for _, key := range kept {
		var v string
		_, hit := cache.GetObject(key)
		if !hit || !cache.GetJSON(ctx, key, &v) {
			t.Fatalf("lost unrelated library entry %s", key)
		}
	}
	if global == e.embyLatestCacheKey(ctx, "", "", 10) || countGeneration == cache.prefixGeneration(embyMediaCountPrefix) {
		t.Fatal("cross-library latest or counts kept their old generation")
	}
	// A late fill completing after the write cannot be seen by a new reader.
	for i, key := range keys("a") {
		cache.SetObject(changed[i], "late", time.Minute)
		if _, found := cache.GetObject(key); found {
			t.Fatalf("reused in-flight result for %s", key)
		}
	}
	after := keys("a")
	cache.DeletePrefix(ctx, "media:emby:")
	if next := keys("a"); next[0] != after[0] || next[5] == after[5] {
		t.Fatal("Emby flush should only change Emby generations")
	}
	cache.invalidateLibraryMedia()
	if keys("a")[0] == after[0] || keys("ab")[0] == kept[0] || cache.bytesUsed != 0 {
		t.Fatal("global invalidation should retire all media entries")
	}
}

func TestMediaCacheEditAndProbeKeepOtherLibraryWarm(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newServiceTestDB(t)
	repos := repository.New(db)
	cache := NewRuntimeCacheService(nil)
	s := NewMediaService(nil, zap.NewNop(), repos).SetRuntimeCache(cache)
	libs := []model.Library{
		{Name: "First", Path: "/first", Type: "movie", Enabled: true},
		{Name: "Second", Path: "/second", Type: "movie", Enabled: true},
		{Name: "Empty", Path: "/empty", Type: "movie", Enabled: true},
	}
	if err := db.Create(&libs).Error; err != nil {
		t.Fatal(err)
	}
	first, second := libs[0].ID, libs[1].ID
	rows := []model.Media{
		{Title: "Original", LibraryID: first, Path: "/first/a.mkv"},
		{Title: "Other", LibraryID: second, Path: "/second/b.mkv"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	load := func() []LibraryPreviewItem {
		t.Helper()
		previews, err := s.ListLibrariesWithPreview(ctx, libs, MediaVisibility{}, 10)
		if err != nil || len(previews) != 3 || len(previews[0].Cards) != 1 || len(previews[1].Cards) != 1 || previews[2].Total != 0 {
			t.Fatalf("unexpected previews, err=%v", err)
		}
		return previews
	}
	load()
	// Observe actual SQL. Rebuilding just the changed library must not include
	// the second library or the cached zero count for the empty library.
	queries := 0
	observe := func(tx *gorm.DB) {
		if tx.DryRun {
			return
		}
		queries++
		for _, arg := range tx.Statement.Vars {
			if arg == second || arg == libs[2].ID {
				t.Errorf("unexpected query for unchanged library: %s", tx.Statement.SQL.String())
			}
		}
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:library_query", observe); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:library_row", observe); err != nil {
		t.Fatal(err)
	}
	title := "Edited"
	m, err := s.UpdateMetadata(ctx, rows[0].ID, MediaMetadataUpdate{Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	if got := load()[0].Cards[0].Rep.Title; got != title {
		t.Fatalf("preview title after edit = %q", got)
	}
	probe := NewMediaProbeService(zap.NewNop(), repos, nil).SetRuntimeCache(cache)
	if err := probe.persistProbe(ctx, m, chapterProbeResult()); err != nil {
		t.Fatal(err)
	}
	if got := load()[0].Cards[0].Rep.Width; got != 3840 {
		t.Fatalf("preview width after probe = %d", got)
	}
	queries = 0
	load()
	counts, err := s.CountLibrariesCached(ctx, []string{second, first, libs[2].ID}, repository.MediaQueryFilter{})
	if err != nil || counts[first] != 1 || counts[second] != 1 || counts[libs[2].ID] != 0 || queries != 0 {
		t.Fatalf("warm counts=%v queries=%d err=%v", counts, queries, err)
	}
}
