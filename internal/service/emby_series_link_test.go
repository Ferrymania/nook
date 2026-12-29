package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

func TestEmbyLinkedSeriesColdLookupKeepsVirtualIDs(t *testing.T) {
	t.Parallel()
	svc := newTestEmbyService(t)
	ctx, db := t.Context(), svc.repo.DB
	lib := seedDiscoveryLibrary(t, svc.repo, "tv")
	publicID := stableEmbyID(embyVirtualSeriesPrefix, lib, "Show")
	storedID := seriesMetadataStorageID(publicID)
	otherID := seriesMetadataStorageID(stableEmbyID(embyVirtualSeriesPrefix, lib, "Other"))
	require.NoError(t, db.Create(&[]model.Series{
		{Base: model.Base{ID: storedID}, LibraryID: lib, Title: "Show"},
		{Base: model.Base{ID: otherID}, LibraryID: lib, Title: "Other"},
	}).Error)
	episodes := []model.Media{
		{LibraryID: lib, SeriesID: storedID, Title: "Show", ScrapeStatus: "matched", Path: "/Show/S01E01.mkv", SeasonNum: 1, EpisodeNum: 1},
		{LibraryID: lib, Title: "Show", Path: "/Show/S01E02.mkv", SeasonNum: 1, EpisodeNum: 2},
		{LibraryID: lib, SeriesID: storedID, Title: "Show", ScrapeStatus: "matched", Path: "/Show/OVA/OVA01.mkv", SeasonNum: 1, EpisodeNum: 1, ContentRating: model.NewContentRating("R", "US", "tmdb")},
		{LibraryID: lib, SeriesID: otherID, Title: "Other", ScrapeStatus: "matched", Path: "/Other/S01E01.mkv", SeasonNum: 1, EpisodeNum: 1, Overview: "unrelated"},
		{LibraryID: lib, Title: "Other", Path: "/Other/S01E02.mkv", SeasonNum: 1, EpisodeNum: 2, Overview: "unrelated"},
	}
	require.NoError(t, db.Create(&episodes).Error)
	// Only full episode reads include the unrelated show's overview marker.
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:linked-series", func(tx *gorm.DB) {
		if rows, ok := tx.Statement.Dest.(*[]model.Media); ok {
			for _, row := range *rows {
				if row.Overview == "unrelated" {
					t.Errorf("loaded unrelated episode in %s", tx.Statement.SQL.String())
				}
			}
		}
	}))

	group, ok, err := svc.findSeriesGroup(ctx, publicID, "")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, publicID, group.ID)
	require.Len(t, group.Episodes, 3)
	for _, tc := range []struct {
		number int
		want   []string
	}{
		{1, []string{episodes[0].ID, episodes[1].ID}},
		{embySeasonOVA, []string{episodes[2].ID}},
	} {
		svc.invalidateSeriesMetadata()
		id := seasonID(publicID, tc.number)
		season, found, err := svc.findSeasonGroup(ctx, id, "")
		require.NoError(t, err)
		require.True(t, found, "season %d", tc.number)
		require.Equal(t, id, season.ID)
		require.Equal(t, publicID, season.SeriesID)
		require.Len(t, season.Episodes, len(tc.want))
		for i, want := range tc.want {
			require.Equal(t, want, season.Episodes[i].ID)
		}
	}

	userItems, err := svc.withFolderUserData(ctx, "", []map[string]any{svc.seriesPayload(group)})
	require.NoError(t, err)
	require.Equal(t, 3, userItems[0]["RecursiveItemCount"])
	require.Equal(t, 2, userItems[0]["ChildCount"])

	restricted := WithContentRatingPolicy(ctx, model.ContentRatingPolicy{MaxContentRatingLevel: 30})
	limited, ok, err := svc.findSeriesGroup(restricted, publicID, "")
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, limited.Episodes, 2)
	group, ok, err = svc.findSeriesGroup(ctx, publicID, "")
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, group.Episodes, 3)

	viewer := model.User{Username: "viewer", Role: "user", AllowedLibraryIDs: `["other-library"]`}
	require.NoError(t, db.Create(&viewer).Error)
	// Check both a warmed cache and a fresh query for a different viewer.
	for range 2 {
		_, ok, err := svc.findSeriesGroup(ctx, publicID, viewer.ID)
		require.NoError(t, err)
		require.False(t, ok)
		_, ok, err = svc.findSeasonGroup(ctx, seasonID(publicID, embySeasonOVA), viewer.ID)
		require.NoError(t, err)
		require.False(t, ok)
		svc.invalidateSeriesMetadata()
	}
}

func TestSeriesLinksOfflineBackfillAndLocalChanges(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	ctx, db := t.Context(), e.repo.DB
	lib := seedDiscoveryLibrary(t, e.repo, "tv")
	other := seedDiscoveryLibrary(t, e.repo, "anime")
	parent := seriesMetadataStorageID(titleSeriesID(lib, "Orchid"))
	require.NoError(t, db.Create(&model.Series{
		Base: model.Base{ID: parent}, LibraryID: lib, Title: "Orchid", TMDbID: 77,
	}).Error)
	rows := []model.Media{
		{LibraryID: lib, Title: "Orchid", Path: "/tv/Orchid/S01E01.mkv", EpisodeNum: 1, ScrapeStatus: "matched", TMDbID: 77},
		{LibraryID: lib, Title: "Orchid", Path: "/tv/Orchid/S01E02.mkv", EpisodeNum: 2, ScrapeStatus: "matched", SeriesID: "explicit"},
		{LibraryID: lib, Title: "Orchid", Path: "/tv/Orchid/S01E03.mkv", EpisodeNum: 3, ScrapeStatus: "pending"},
		{LibraryID: other, Title: "Orchid", Path: "/anime/Orchid/S01E01.mkv", EpisodeNum: 1, ScrapeStatus: "matched"},
		{LibraryID: lib, Title: "Orchid", Path: "/tv/Orchid.mkv", ScrapeStatus: "matched"},
		{LibraryID: lib, Title: "Orchid", Path: "/tv/Orchid/S01E04.mkv", EpisodeNum: 4, ScrapeStatus: "matched", TMDbID: 88},
	}
	require.NoError(t, db.Create(&rows).Error)
	require.NoError(t, db.Model(&rows[0]).UpdateColumn("series_id", nil).Error)
	var writes int64
	require.NoError(t, db.Callback().Update().After("gorm:update").Register("test:series-writes", func(tx *gorm.DB) {
		writes += tx.RowsAffected
	}))
	scraper := &ScraperService{repo: e.repo, log: e.log}
	scraper.backfillSeriesMetadata(ctx)
	scraper.backfillSeriesMetadata(ctx)
	require.EqualValues(t, 1, writes)
	for i, want := range []string{parent, "explicit", "", "", "", ""} {
		got, err := e.repo.Media.FindByID(ctx, rows[i].ID)
		require.NoError(t, err)
		require.Equal(t, want, got.SeriesID)
		require.WithinDuration(t, rows[i].UpdatedAt, got.UpdatedAt, time.Microsecond)
	}

	scanner := &ScannerService{repo: e.repo, log: e.log}
	batch := newLocalMediaWriteBatch(scanner, ctx, &ScanResult{}, 10)
	episode := model.Media{LibraryID: lib, Title: "Orchid", Path: "/tv/Orchid/S01E05.mkv", EpisodeNum: 5, ScrapeStatus: "matched"}
	batch.Add(episode.Path, &episode)
	batch.Flush()
	got, err := e.repo.Media.FindByID(ctx, episode.ID)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, parent, got.SeriesID)

	title := "Different"
	media := NewMediaService(e.cfg, e.log, e.repo)
	got, err = media.UpdateMetadata(ctx, got.ID, MediaMetadataUpdate{Title: &title})
	require.NoError(t, err)
	require.Empty(t, got.SeriesID)
	require.Equal(t, titleSeriesID(lib, title), e.seriesIDForMedia(ctx, got))

	title = "S01E01"
	got, err = media.UpdateMetadata(ctx, rows[0].ID, MediaMetadataUpdate{Title: &title})
	require.NoError(t, err)
	require.Empty(t, got.SeriesID)
	require.Equal(t, titleSeriesID(lib, "Orchid"), e.seriesIDForMedia(ctx, got))
}

func TestSeriesLinkNextUpIncludesPendingEpisode(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	lib := seedDiscoveryLibrary(t, e.repo, "tv")
	sid := seriesMetadataStorageID(titleSeriesID(lib, "Show"))
	seedEpisode(t, e.repo, lib, sid, "Show", 1, 1, nil, true)
	seedEpisode(t, e.repo, lib, "", "Show", 1, 2, nil, false)
	seedEpisode(t, e.repo, lib, sid, "Show", 1, 3, nil, false)
	require.Equal(t, []string{"S1E2"}, nextUpIDs(t, e.discoveryService(), MediaVisibility{}))
}
