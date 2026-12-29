package service

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

// Resume and NextUp share the same selection rules, but only Resume includes
// movies and reports a total before pagination.
type resumeQuery struct {
	userID, seriesID string
	visibility       MediaVisibility
	includeMovies    bool
	start, limit     int
	matches          func(*model.Media) bool
}

type resumePage struct {
	rows     []model.Media
	total    int
	history  map[string]*model.PlaybackHistory
	settings map[string]LibraryPlaybackSettings
}

type resumeAnchor struct {
	model.Media
	LibraryPlaybackSettings `gorm:"embedded"`
	PositionMs, DurationMs  int64
	Completed               bool
}

const resumeKeys = "media.id, media.library_id, media.series_id, media.title, media.season_num, media.episode_num"
const resumeScopeKeys = ", media.original_name, media.scrape_status, media.path"

// Limit the history window before applying eligibility and visibility, just as
// on the home screen. A detail request has its own window for the requested show.
func (q resumeQuery) anchors(db *gorm.DB) ([]resumeAnchor, error) {
	recent := db.Model(&model.PlaybackHistory{}).
		Where("user_id = ? AND (position_ms > 0 OR completed = ?)", q.userID, true)
	window := nextUpHistoryScanLimit
	if q.includeMovies {
		window = continueWatchingHistoryLimit
		recent = recent.Where("media_id IN (?)", db.Model(&model.Media{}).Select("id"))
	}
	if q.seriesID != "" {
		scope := db.Where("series_id = ?", q.seriesID)
		if strings.HasPrefix(q.seriesID, embyVirtualSeriesPrefix) {
			scope = scope.Or("series_id = ?", seriesMetadataStorageID(q.seriesID))
			// Unlinked episodes derive their public ID from the path or title.
			// Check only this viewer's watched, visible, unlinked episode keys.
			var keys []model.Media
			unlinked := db.Model(&model.Media{}).Select(resumeKeys+resumeScopeKeys).
				Where("series_id IS NULL OR series_id = ''").Where("season_num > 0 OR episode_num > 0").
				Where("id IN (?)", recent.Session(&gorm.Session{}).Select("media_id"))
			if err := q.visibility.applyToMedia(unlinked).Find(&keys).Error; err != nil {
				return nil, err
			}
			var ids []string
			for i := range keys {
				if q.matches(&keys[i]) {
					ids = append(ids, keys[i].ID)
				}
			}
			if len(ids) > 0 {
				scope = scope.Or("id IN ?", ids)
			}
		}
		recent = recent.Where("media_id IN (?)", db.Model(&model.Media{}).Select("id").Where(scope))
	}
	recent = recent.Select("id, media_id, position_ms, duration_ms, completed, watched_at").
		Order("watched_at DESC, id ASC").Limit(window)
	cols := resumeKeys
	if q.matches != nil {
		cols += resumeScopeKeys
	}
	var rows []resumeAnchor
	anchors := db.Model(&model.Media{}).
		Select(cols+", media.duration_sec, recent.position_ms, recent.duration_ms, recent.completed, "+playbackSettingsColumns).
		Joins("JOIN (?) AS recent ON recent.media_id = media.id", recent).
		Joins(playbackSettingsJoin).Order("recent.watched_at DESC, recent.id ASC")
	err := q.visibility.applyToMedia(anchors).Find(&rows).Error
	return rows, err
}

func (s *MediaDiscoveryService) resumePage(ctx context.Context, q resumeQuery) (resumePage, error) {
	db := s.repo.DB.WithContext(ctx)
	rows, err := q.anchors(db)
	if err != nil {
		return resumePage{}, err
	}
	page := resumePage{
		history:  make(map[string]*model.PlaybackHistory, len(rows)),
		settings: make(map[string]LibraryPlaybackSettings),
	}
	seen := make(map[string]bool)
	ids := make([]string, 0, len(rows))
	var finished []*model.Media
	for i := range rows {
		row := &rows[i]
		m := &row.Media
		h := &model.PlaybackHistory{
			MediaID: m.ID, PositionMs: row.PositionMs, DurationMs: row.DurationMs, Completed: row.Completed,
		}
		page.history[m.ID] = h
		page.settings[m.LibraryID] = row.LibraryPlaybackSettings
		policy := mediaPlaybackPolicy{LibraryPlaybackSettings: row.LibraryPlaybackSettings, DurationSec: int64(m.DurationSec)}
		if !h.Completed && !policy.resumable(policy.historyWithDuration(h)) {
			continue
		}
		if q.matches != nil && !q.matches(m) {
			continue
		}
		if !mediaIsEpisode(m) {
			if q.includeMovies && !h.Completed {
				ids = append(ids, m.ID)
			}
			continue
		}
		// Claim even an ended series so older partial progress cannot revive it.
		key := seriesGroupKey(m)
		if seen[key] {
			continue
		}
		seen[key] = true
		ids = append(ids, m.ID)
		if h.Completed {
			finished = append(finished, m)
		}
	}

	if len(finished) > 0 {
		next, err := q.nextEpisodes(db, finished)
		if err != nil {
			return resumePage{}, err
		}
		kept := ids[:0]
		for _, id := range ids {
			if page.history[id].Completed {
				id = next[id]
			}
			if id != "" {
				kept = append(kept, id)
			}
		}
		ids = kept
	}

	page.total = len(ids)
	ids = pageSlice(ids, q.start, q.limit)
	if len(ids) == 0 {
		return page, nil
	}
	var media []model.Media
	if err := q.visibility.applyToMedia(db.Where("id IN ?", ids)).Find(&media).Error; err != nil {
		return resumePage{}, err
	}
	byID := make(map[string]*model.Media, len(media))
	for i := range media {
		byID[media[i].ID] = &media[i]
	}
	page.rows = make([]model.Media, 0, len(media))
	for _, id := range ids {
		if m := byID[id]; m != nil {
			page.rows = append(page.rows, *m)
		}
	}
	return page, nil
}

// One batched lookup for completed anchors. LIMIT 1 applies per show, after
// excluding this user's completed episodes and any invisible candidates.
func (q resumeQuery) nextEpisodes(db *gorm.DB, finished []*model.Media) (map[string]string, error) {
	values := make([]string, 0, len(finished))
	args := make([]any, 0, len(finished)*6)
	for _, m := range finished {
		sid := strings.TrimSpace(m.SeriesID)
		var title any
		if sid == "" || hasDerivedSeriesLink(m) {
			sid = seriesMetadataStorageID(titleSeriesID(m.LibraryID, m.Title))
			title = m.Title
		}
		values = append(values, "(?::text, ?::text, ?::text, ?::text, ?::bigint, ?::bigint)")
		args = append(args, m.ID, m.LibraryID, sid, title, m.SeasonNum, m.EpisodeNum)
	}
	// Keep the linked lookup ordered by the existing (library, series,
	// season, episode) index. During linking, the next episode may still
	// be under the title key, so compare the first result from each branch.
	cols := "media.id, media.season_num, media.episode_num"
	if q.matches != nil {
		cols = resumeKeys + resumeScopeKeys
	}
	done := db.Model(&model.PlaybackHistory{}).Select("1").
		Where("user_id = ? AND media_id = media.id AND completed = ?", q.userID, true)
	first := func(condition, numbers string) *gorm.DB {
		candidate := db.Model(&model.Media{}).Select(cols+", media.created_at").
			Where("media.library_id = watched.lib").Where(condition).
			Where("media.season_num > 0 OR media.episode_num > 0").
			Where("("+numbers+") > (watched.season, watched.episode)").
			Where("NOT EXISTS (?)", done).
			Order(numbers + ", media.created_at, media.id").Limit(1)
		return q.visibility.applyToMedia(candidate)
	}
	linked := first("media.series_id = watched.sid AND (watched.name IS NULL OR media.title = watched.name)",
		"media.season_num, media.episode_num")
	// Unlinked files can have missing numbers. Use the same zero values as
	// the media model and let the title / series indexes narrow the search.
	unlinked := first("watched.name IS NOT NULL AND media.title = watched.name AND (media.series_id IS NULL OR media.series_id = '')",
		"COALESCE(media.season_num, 0), COALESCE(media.episode_num, 0)")
	candidate := db.Table("((?) UNION ALL (?)) AS choices", linked, unlinked).
		Select("*").Order("COALESCE(season_num, 0), COALESCE(episode_num, 0), created_at, id").Limit(1)
	var found []struct {
		AnchorID string
		model.Media
	}
	err := db.Table("(VALUES "+strings.Join(values, ",")+") AS watched(anchor_id, lib, sid, name, season, episode)", args...).
		Select("watched.anchor_id, candidate.*").
		Joins("JOIN LATERAL (?) AS candidate ON TRUE", candidate).Scan(&found).Error
	if err != nil {
		return nil, err
	}
	next := make(map[string]string, len(found))
	for i := range found {
		if q.matches == nil || q.matches(&found[i].Media) {
			next[found[i].AnchorID] = found[i].ID
		}
	}
	return next, nil
}
