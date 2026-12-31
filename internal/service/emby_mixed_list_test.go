package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

func TestEmbyMixedListPagingAndPlayback(t *testing.T) {
	t.Parallel()
	ctx, e := t.Context(), newTestEmbyService(t)
	movies := seedDiscoveryLibrary(t, e.repo, "movie")
	tv := seedDiscoveryLibrary(t, e.repo, "tv")
	showID := titleSeriesID(tv, "Signal")
	show := model.Series{
		Base: model.Base{ID: seriesMetadataStorageID(showID)}, LibraryID: tv, Title: "Signal",
		Rating: 8, Overview: "Series synopsis", PosterURL: "/posters/signal.jpg",
	}
	require.NoError(t, e.repo.DB.Create(&show).Error)
	rows := []model.Media{
		{LibraryID: movies, Title: "First", Path: "/movie/first.mkv", Rating: 9},
		{LibraryID: movies, Title: "Film", Path: "/movie/film.strm", TMDbID: 123, Width: 3840, STRMURL: "https://example.invalid/film.mkv", Rating: 5},
		{LibraryID: movies, Title: "Film", Path: "/movie/film.mkv", TMDbID: 123, Width: 1920, Rating: 7, Overview: "Movie synopsis", DurationSec: 4500, AudioCodec: "aac"},
		{LibraryID: tv, SeriesID: show.ID, Title: show.Title, Path: "/tv/Signal/S01E01.mkv", SeasonNum: 1, EpisodeNum: 1, Rating: 1},
		{LibraryID: tv, SeriesID: show.ID, Title: show.Title, Path: "/tv/Signal/S02E01.mkv", SeasonNum: 2, EpisodeNum: 1, EpisodeTitle: "Reunion", DurationSec: 1500, VideoCodec: "hevc"},
		{LibraryID: tv, Title: "Last", Path: "/tv/Last/S01E01.mkv", SeasonNum: 1, EpisodeNum: 1, Rating: 6},
	}
	require.NoError(t, e.repo.DB.Create(&rows).Error)

	// Apply the series rating and prefer the local version before cutting the page.
	page, err := e.Items(ctx, ItemsParams{
		Recursive: true, IncludeItemTypes: []string{"Movie", "Series"},
		SortBy: "CommunityRating", SortOrder: "Descending", StartIndex: 1, Limit: 2,
	})
	require.NoError(t, err)
	require.Equal(t, 4, page["TotalRecordCount"])
	require.Equal(t, 1, page["StartIndex"])
	items := page["Items"].([]map[string]any)
	require.Len(t, items, 2)
	require.Equal(t, showID, items[0]["Id"])
	require.Equal(t, show.Overview, items[0]["Overview"])
	require.NotEmpty(t, items[0]["PrimaryImageTag"])
	require.EqualValues(t, 2, items[0]["RecursiveItemCount"])
	require.EqualValues(t, 2, items[0]["ChildCount"])
	require.Equal(t, rows[2].ID, items[1]["Id"])
	require.Equal(t, rows[2].Overview, items[1]["Overview"])
	require.Len(t, items[1]["MediaSources"], 2)
	require.Equal(t, e.itemPayload(ctx, &rows[2], false, 0, false)["MediaSources"], items[1]["MediaSources"])

	// PlaybackInfo must still resolve both the preferred movie and a direct
	// play request on the series card (which starts at its first episode).
	for _, tc := range []struct {
		card  map[string]any
		first string
		count int
	}{{items[1], rows[2].ID, 2}, {items[0], rows[3].ID, 1}} {
		info, err := e.PlaybackInfo(ctx, tc.card["Id"].(string), "viewer")
		require.NoError(t, err)
		sources := info["MediaSources"].([]map[string]any)
		require.Len(t, sources, tc.count)
		require.Equal(t, tc.first, sources[0]["Id"])
		require.Equal(t, "/Videos/"+tc.first+"/stream.mkv", sources[0]["DirectStreamUrl"])
		if tc.count == 2 {
			require.Equal(t, rows[1].ID, sources[1]["Id"])
			require.Equal(t, true, sources[1]["IsRemote"])
			require.Equal(t, false, sources[1]["SupportsTranscoding"])
		}
	}

	// Opening a card immediately must not consume incomplete episodes from a list cache.
	detail, err := e.Items(ctx, ItemsParams{ParentID: showID, IncludeItemTypes: []string{"Episode"}})
	require.NoError(t, err)
	episodes := detail["Items"].([]map[string]any)
	require.Len(t, episodes, 2)
	require.Equal(t, rows[4].ID, episodes[1]["Id"])
	require.Equal(t, rows[4].EpisodeTitle, episodes[1]["Name"])
	require.Equal(t, e.itemPayload(ctx, &rows[4], false, 0, false)["MediaSources"], episodes[1]["MediaSources"])
}

func TestEmbyMixedListFilters(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	movies := seedDiscoveryLibrary(t, e.repo, "movie")
	tv := seedDiscoveryLibrary(t, e.repo, "tv")
	hidden := seedDiscoveryLibrary(t, e.repo, "anime")
	user := model.User{Username: "viewer", PasswordHash: "unused", AllowedLibraryIDs: fmt.Sprintf("[%q,%q]", movies, tv)}
	require.NoError(t, e.repo.DB.Create(&user).Error)
	pg := model.NewContentRating("PG", "US", "tmdb")
	show := model.Series{LibraryID: tv, Title: "A show", TMDbID: 7, ContentRating: pg}
	require.NoError(t, e.repo.DB.Create(&show).Error)
	rows := []model.Media{
		{LibraryID: tv, SeriesID: show.ID, Title: "A show", Path: "/tv/A/S01E01.mkv", SeasonNum: 1, EpisodeNum: 1},
		{LibraryID: movies, Title: "B film", Path: "/movie/b.mkv", TMDbID: 8, ContentRating: pg},
		{LibraryID: hidden, Title: "Hidden", Path: "/hidden/S01E01.mkv", SeasonNum: 1, EpisodeNum: 1, TMDbID: 7, ContentRating: pg},
		{LibraryID: movies, Title: "Unrated", Path: "/movie/unrated.mkv", TMDbID: 9},
		{LibraryID: movies, Title: "Other", Path: "/movie/other.mkv", TMDbID: 10, ContentRating: pg},
	}
	require.NoError(t, e.repo.DB.Create(&rows).Error)
	// The episode has neither a rating nor a provider ID. Both come from the parent.
	page, err := e.Items(t.Context(), ItemsParams{
		UserID: user.ID, IncludeItemTypes: []string{"Movie", "Series"}, SortBy: "SortName",
		AnyProviderIDEquals: "Tmdb.7,Tmdb.8,Tmdb.9", EmbyCatalogueFilter: EmbyCatalogueFilter{OfficialRatings: []string{"PG"}},
	})
	require.NoError(t, err)
	require.Equal(t, 2, page["TotalRecordCount"])
	items := page["Items"].([]map[string]any)
	require.Len(t, items, 2)
	require.Equal(t, show.ID, items[0]["Id"])
	require.Equal(t, rows[1].ID, items[1]["Id"])
}

func TestEmbyMixedListOnlyLoadsPageDetails(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	ctx, db := t.Context(), e.repo.DB
	movies := seedDiscoveryLibrary(t, e.repo, "movie")
	tv := seedDiscoveryLibrary(t, e.repo, "tv")
	show := model.Series{LibraryID: tv, Title: "Long", Overview: "Off page"}
	require.NoError(t, db.Create(&show).Error)
	var rows []model.Media
	for i := range 24 {
		title := fmt.Sprintf("Film%02d", i)
		rows = append(rows, model.Media{LibraryID: movies, Title: title, Path: "/movie/" + title + ".mkv", Overview: title})
	}
	for i := range 563 {
		rows = append(rows, model.Media{LibraryID: tv, SeriesID: show.ID, Title: show.Title, Path: fmt.Sprintf("/tv/Long/S01E%d.mkv", i+1),
			SeasonNum: 1, EpisodeNum: i + 1, Overview: "Off page"})
	}
	require.NoError(t, db.CreateInBatches(&rows, 100).Error)

	// The candidate query should return one representative for a linked
	// series, even for a page that does not display the show.
	var representatives []model.Media
	episodes := db.Model(&model.Media{}).Where("library_id = ?", tv).Order(mediaReleaseOrderSQL(true)).Limit(embySeriesGroupingLimit)
	require.NoError(t, mixedSeriesRepresentatives(db, episodes, "sortname").Scan(&representatives).Error)
	require.Len(t, representatives, 1)
	require.Empty(t, representatives[0].Overview)

	var details []string
	record := func(tx *gorm.DB) {
		if tx.DryRun {
			return
		}
		switch dest := tx.Statement.Dest.(type) {
		case *[]model.Media:
			for _, m := range *dest {
				if m.Overview != "" {
					details = append(details, m.ID)
				}
			}
		case *[]model.Series:
			for _, s := range *dest {
				if s.Overview != "" {
					details = append(details, s.ID)
				}
			}
		}
	}
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:mixed_page", record))
	params := ItemsParams{IncludeItemTypes: []string{"Movie", "Series"}, SortBy: "SortName", StartIndex: 2, Limit: 2}
	page, err := e.Items(ctx, params)
	require.NoError(t, err)
	require.Equal(t, 25, page["TotalRecordCount"])
	require.ElementsMatch(t, []string{rows[2].ID, rows[3].ID}, details)
	details = nil
	params.StartIndex = 25
	page, err = e.Items(ctx, params)
	require.NoError(t, err)
	require.Equal(t, 25, page["TotalRecordCount"])
	require.Empty(t, page["Items"])
	require.Empty(t, details)
}

func TestEmbyMixedListSeriesSortAndScope(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	ctx, db := t.Context(), e.repo.DB
	tv := seedDiscoveryLibrary(t, e.repo, "tv")
	movies := seedDiscoveryLibrary(t, e.repo, "movie")
	showID := titleSeriesID(tv, "Signal")
	link := seriesMetadataStorageID(showID)
	stamp := func(day int) model.Base {
		return model.Base{CreatedAt: time.Date(2025, 1, day, 0, 0, 0, 0, time.UTC)}
	}
	// The latest premiere, earliest import, last import and first positive
	// rating come from different episodes. One episode is not yet linked.
	rows := []model.Media{
		{Base: stamp(3), LibraryID: tv, Title: "Signal", SeriesID: link, SeasonNum: 1, EpisodeNum: 1, Path: "/tv/Signal/S01E01.mkv", ReleaseDate: "2025-01-10", Genres: "Drama"},
		{Base: stamp(1), LibraryID: tv, Title: "Signal", SeriesID: link, SeasonNum: 1, EpisodeNum: 2, Path: "/tv/Signal/S01E02.mkv", ReleaseDate: "2025-01-09", Rating: 8},
		{Base: stamp(6), LibraryID: tv, Title: "Signal", SeriesID: link, SeasonNum: 1, EpisodeNum: 3, Path: "/tv/Signal/S01E03.mkv", ReleaseDate: "2025-01-08", Rating: 5},
		{Base: stamp(4), LibraryID: tv, Title: "Signal", SeasonNum: 2, EpisodeNum: 1, Path: "/tv/Signal/S02E01.mkv", ReleaseDate: "2025-01-07", Genres: "Action"},
		{Base: stamp(2), LibraryID: movies, Title: "Movie", Path: "/movie/film.mkv", ReleaseDate: "2025-01-09", Rating: 7},
		{Base: stamp(7), LibraryID: tv, Title: "Signal", SeriesID: link, SeasonNum: 1, EpisodeNum: 4, Path: "/tv/Signal/S01E04.mkv", ReleaseDate: "2025-01-12", Rating: 2},
	}
	require.NoError(t, db.Create(&rows).Error)
	require.NoError(t, db.Delete(&rows[5]).Error)
	for _, tc := range []struct{ sort, order string }{
		{"DateCreated", "Ascending"}, {"DateLastMediaAdded", "Descending"}, {"CommunityRating", "Descending"}, {"PremiereDate", "Descending"},
	} {
		page, err := e.Items(ctx, ItemsParams{IncludeItemTypes: []string{"Movie", "Series"}, SortBy: tc.sort, SortOrder: tc.order, Limit: 1})
		require.NoError(t, err)
		require.Equal(t, 2, page["TotalRecordCount"])
		items := page["Items"].([]map[string]any)
		require.Len(t, items, 1)
		item := items[0]
		require.Equal(t, showID, item["Id"], tc.sort)
		require.EqualValues(t, 4, item["RecursiveItemCount"])
		require.EqualValues(t, 2, item["ChildCount"])
		require.EqualValues(t, 8, item["CommunityRating"])
		require.True(t, rows[1].CreatedAt.Equal(item["DateCreated"].(time.Time)))
		require.True(t, rows[2].CreatedAt.Equal(item["DateLastMediaAdded"].(time.Time)))
		require.Len(t, item["Genres"], 2)
	}
}
