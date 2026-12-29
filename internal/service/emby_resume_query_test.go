package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

func TestResumeLoadsOnlyPageAndReusesHistory(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	ctx, db := t.Context(), e.repo.DB
	lib := seedDiscoveryLibrary(t, e.repo, "tv")
	now := time.Now()
	episodes := make([]model.Media, 563)
	for i := range episodes {
		episodes[i] = model.Media{LibraryID: lib, SeriesID: "long", Title: "Long", SeasonNum: 1, EpisodeNum: i + 1,
			Path: fmt.Sprintf("/Long/S01E%d.mkv", i+1), Genres: "Drama", DurationSec: 600}
	}
	require.NoError(t, db.CreateInBatches(&episodes, 100).Error)
	// A higher-quality alternative must not replace the version in progress.
	alternate := model.Media{LibraryID: lib, SeriesID: "long", Title: "Long", SeasonNum: 1, EpisodeNum: 1,
		Path: "/Long/S01E1.4K.mkv", Width: 3840, DurationSec: 620}
	require.NoError(t, db.Create(&alternate).Error)
	other := seedEpisode(t, e.repo, lib, "other", "Other", 1, 1, &now, false)
	require.NoError(t, db.Create(&model.PlaybackHistory{UserID: "user-1", MediaID: episodes[0].ID,
		PositionMs: 120000, WatchedAt: now.Add(-time.Hour)}).Error)
	require.NoError(t, db.Create(&[]model.Favorite{
		{UserID: "user-1", MediaID: other.ID}, {UserID: "user-1", MediaID: episodes[0].ID},
	}).Error)

	var full, favorites []string
	var histories, policies, lookups int
	record := func(tx *gorm.DB) {
		if tx.DryRun {
			return
		}
		sql := tx.Statement.SQL.String()
		if strings.Contains(sql, "playback_histories") {
			histories++
		}
		if strings.Contains(sql, "min_resume_pct") {
			policies++
		}
		if strings.Contains(sql, "LATERAL") {
			lookups++
		}
		switch dest := tx.Statement.Dest.(type) {
		case *[]model.Media:
			if len(tx.Statement.Selects) == 0 {
				for _, m := range *dest {
					full = append(full, m.ID)
				}
			}
		case *[]model.Favorite:
			for _, f := range *dest {
				favorites = append(favorites, f.MediaID)
			}
		}
	}
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:resume-query", record))
	require.NoError(t, db.Callback().Row().After("gorm:row").Register("test:resume-row", record))
	out, err := e.ResumeItems(ctx, "user-1", "", 1, 1)
	require.Equal(t, []string{episodes[0].ID}, continueWatchingIDs(t, out, err))
	require.EqualValues(t, 2, out["TotalRecordCount"])
	item := out["Items"].([]map[string]any)[0]
	sources := item["MediaSources"].([]map[string]any)
	require.Len(t, sources, 2)
	require.Equal(t, episodes[0].ID, sources[0]["Id"])
	require.Equal(t, alternate.ID, sources[1]["Id"])
	data := item["UserData"].(map[string]any)
	require.Equal(t, true, data["IsFavorite"])
	require.EqualValues(t, 1200000000, data["PlaybackPositionTicks"])
	require.Equal(t, []string{episodes[0].ID}, full)
	require.Equal(t, full, favorites)
	require.Equal(t, 1, histories)
	require.Equal(t, 1, policies)
	require.Zero(t, lookups)

	require.NoError(t, db.Model(&model.PlaybackHistory{}).Where("media_id = ?", episodes[0].ID).Update("completed", true).Error)
	full = nil
	out, err = e.ResumeItems(ctx, "user-1", "", 1, 1)
	require.Equal(t, []string{episodes[1].ID}, continueWatchingIDs(t, out, err))
	require.Equal(t, []string{episodes[1].ID}, full)
	require.Equal(t, 1, lookups)
	info, err := e.PlaybackInfo(ctx, episodes[0].ID, "user-1")
	require.NoError(t, err)
	play := info["MediaSources"].([]map[string]any)
	require.Len(t, play, 2)
	require.Equal(t, sources[0]["Id"], play[0]["Id"])
	require.NotEmpty(t, play[0]["DirectStreamUrl"])
}

func TestNextUpScopesBeforeHistoryLimit(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	ctx, db := t.Context(), e.repo.DB
	lib := seedDiscoveryLibrary(t, e.repo, "tv")
	publicID := titleSeriesID(lib, "Target")
	sid := seriesMetadataStorageID(publicID)
	old := time.Now().Add(-time.Hour)
	first := seedEpisode(t, e.repo, lib, sid, "Target", 1, 1, &old, true)
	second := seedEpisode(t, e.repo, lib, sid, "Target", 1, 2, nil, false)
	seedEpisode(t, e.repo, lib, "explicit", "Explicit", 1, 1, &old, true)
	explicit := seedEpisode(t, e.repo, lib, "explicit", "Explicit", 1, 2, nil, false)
	var histories []model.PlaybackHistory
	var others []model.Media
	for i := range nextUpHistoryScanLimit {
		id := fmt.Sprintf("other-%d", i)
		others = append(others, model.Media{Base: model.Base{ID: id}, LibraryID: lib, Title: "Other", SeriesID: "other",
			SeasonNum: 1, EpisodeNum: i + 1, Path: "/Other/" + id + ".mkv"})
		histories = append(histories, model.PlaybackHistory{UserID: "user-1", MediaID: id,
			Completed: true, WatchedAt: time.Now()})
	}
	require.NoError(t, db.Create(&others).Error)
	require.NoError(t, db.Create(&histories).Error)
	for _, pair := range [][2]string{{"explicit", explicit.ID}, {publicID, second.ID}} {
		out, err := e.NextUp(ctx, "user-1", pair[0], 1)
		require.Equal(t, []string{pair[1]}, continueWatchingIDs(t, out, err))
	}
	// The same public ID must work during partial series linking.
	require.NoError(t, db.Model(first).Updates(map[string]any{"series_id": "", "scrape_status": "matched"}).Error)
	out, err := e.NextUp(ctx, "user-1", publicID, 1)
	require.Equal(t, []string{second.ID}, continueWatchingIDs(t, out, err))
}

func TestResumeNextEpisodeVisibilityAndSavedProgress(t *testing.T) {
	t.Parallel()
	e := newTestEmbyService(t)
	db := e.repo.DB
	lib := seedDiscoveryLibrary(t, e.repo, "tv")
	ctx := WithContentRatingPolicy(t.Context(), model.ContentRatingPolicy{MaxContentRatingLevel: 30})
	seedEpisode(t, e.repo, lib, "show", "Show", 1, 1, nil, true)
	hidden := seedEpisode(t, e.repo, lib, "show", "Show", 1, 2, nil, false)
	require.NoError(t, db.Model(hidden).Update("content_rating_level", 80).Error)
	deleted := seedEpisode(t, e.repo, lib, "show", "Show", 1, 3, nil, false)
	require.NoError(t, db.Delete(deleted).Error)
	next := seedEpisode(t, e.repo, lib, "show", "Show", 2, 1, nil, false)
	require.NoError(t, db.Create(&[]model.PlaybackHistory{
		{UserID: "other", MediaID: next.ID, Completed: true},
		{UserID: "user-1", MediaID: next.ID, WatchedAt: time.Now().Add(-2 * time.Hour), PositionMs: 90000, DurationMs: 600000},
	}).Error)
	out, err := e.ResumeItems(ctx, "user-1", seasonID("show", 1), 10, 0)
	require.Empty(t, continueWatchingIDs(t, out, err))
	// The saved progress for the next episode falls outside the recent window.
	var earlier []model.PlaybackHistory
	var movies []model.Media
	for i := range continueWatchingHistoryLimit {
		id := fmt.Sprintf("movie-%d", i)
		movies = append(movies, model.Media{Base: model.Base{ID: id}, LibraryID: lib, Title: id, Path: "/movies/" + id + ".mkv"})
		earlier = append(earlier, model.PlaybackHistory{UserID: "user-1", MediaID: id, Completed: true, WatchedAt: time.Now().Add(-90 * time.Minute)})
	}
	require.NoError(t, db.Create(&movies).Error)
	require.NoError(t, db.Create(&earlier).Error)
	for _, minimum := range []int{5, 20} {
		require.NoError(t, db.Model(&model.Library{}).Where("id = ?", lib).Update("min_resume_pct", minimum).Error)
		out, err = e.ResumeItems(ctx, "user-1", "", 1, 0)
		require.Equal(t, []string{next.ID}, continueWatchingIDs(t, out, err))
		data := out["Items"].([]map[string]any)[0]["UserData"].(map[string]any)
		want := int64(900000000)
		if minimum == 20 {
			want = 0
		}
		require.Equal(t, want, data["PlaybackPositionTicks"])
	}
}
