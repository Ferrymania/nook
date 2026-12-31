package service

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Use the same eligibility check when selecting and writing. A manual edit,
// rematch or newer scrape can complete while the TMDB request is in flight.
func dueContentRatings(q *gorm.DB, cutoff time.Time) *gorm.DB {
	return q.Where("content_rating_source NOT IN ?", []string{"manual", "nfo"}).
		Where("(content_rating_checked_at IS NULL OR content_rating_checked_at <= ?) AND (rating_country <> 'US' OR content_rating_level = 0)", cutoff)
}

func (s *ScraperService) refreshContentRatings(ctx context.Context) {
	for ctx.Err() == nil {
		if s.tmdb != nil && s.tmdb.resolveAPIKey(ctx) != "" {
			if err := s.refreshDueContentRatings(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("refresh content ratings", zap.Error(err))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

type ratingWork struct {
	tmdbID int
	kind   string
}

type ratingTargets struct {
	mediaIDs  []string
	seriesIDs []string
	libraries map[string]bool
}

func (s *ScraperService) refreshDueContentRatings(ctx context.Context) error {
	db := s.repo.DB.WithContext(ctx)
	var libraries []model.Library
	if err := db.Where("enabled = ?", true).Find(&libraries).Error; err != nil {
		return err
	}
	libByID := make(map[string]*model.Library)
	var libIDs []string
	for i := range libraries {
		lib := &libraries[i]
		if (lib.Type == "movie" || librarySupportsSeasons(lib)) && slices.Contains(libraryScrapeSettings(lib).Providers, "tmdb") {
			libByID[lib.ID] = lib
			libIDs = append(libIDs, lib.ID)
		}
	}
	if len(libIDs) == 0 {
		return nil
	}
	cutoff := time.Now().UTC().Add(-7 * 24 * time.Hour)
	media := dueContentRatings(db.Model(&model.Media{}).Where("library_id IN ?", libIDs), cutoff)
	series := dueContentRatings(db.Model(&model.Series{}).Where("library_id IN ?", libIDs), cutoff).
		Where("EXISTS (SELECT 1 FROM media m WHERE m.library_id = series.library_id AND m.tm_db_id = series.tm_db_id AND m.deleted_at IS NULL)")
	// Fetch each distinct provider ID once, then load its candidate rows in batches.
	var dueIDs []int
	if err := db.Raw("? UNION ? ORDER BY tm_db_id",
		media.Session(&gorm.Session{}).Select("tm_db_id").Where("tm_db_id > 0"),
		series.Session(&gorm.Session{}).Select("tm_db_id").Where("tm_db_id > 0")).Scan(&dueIDs).Error; err != nil {
		return err
	}
	for ids := range slices.Chunk(dueIDs, 32) {
		var files []model.Media
		if err := media.Session(&gorm.Session{}).Select("id, library_id, tm_db_id, title, path, season_num, episode_num").Where("tm_db_id IN ?", ids).Find(&files).Error; err != nil {
			return err
		}
		var shows []model.Series
		if err := series.Session(&gorm.Session{}).Select("id, library_id, tm_db_id").Where("tm_db_id IN ?", ids).Find(&shows).Error; err != nil {
			return err
		}
		works := make(map[ratingWork]ratingTargets)
		for _, m := range files {
			kind := "movie"
			if mediaIsEpisodic(&m, libByID[m.LibraryID]) {
				kind = "tv"
			}
			key := ratingWork{m.TMDbID, kind}
			t := works[key]
			t.mediaIDs = append(t.mediaIDs, m.ID)
			if t.libraries == nil {
				t.libraries = make(map[string]bool)
			}
			t.libraries[m.LibraryID] = true
			works[key] = t
		}
		for _, show := range shows {
			key := ratingWork{show.TMDbID, "tv"}
			t := works[key]
			t.seriesIDs = append(t.seriesIDs, show.ID)
			if t.libraries == nil {
				t.libraries = make(map[string]bool)
			}
			t.libraries[show.LibraryID] = true
			works[key] = t
		}
		for key, targets := range works {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			details, err := s.tmdb.GetDetails(ctx, key.tmdbID, key.kind)
			if err != nil || details.ContentRatingCheckedAt == nil {
				// Retry on the next pass. Provider errors can contain a URL with credentials.
				s.log.Debug("TMDB content rating unavailable", zap.Int("tmdb_id", key.tmdbID), zap.String("type", key.kind))
				continue
			}
			if err := db.Transaction(func(tx *gorm.DB) error {
				if err := updateDueRatings(tx.Model(&model.Media{}), targets.mediaIDs, key.tmdbID, cutoff, details.ContentRating); err != nil {
					return err
				}
				return updateDueRatings(tx.Model(&model.Series{}), targets.seriesIDs, key.tmdbID, cutoff, details.ContentRating)
			}); err != nil {
				return err
			}
			if details.OfficialRating != "" {
				s.cache.invalidateLibraryMedia(slices.Collect(maps.Keys(targets.libraries))...)
				if s.onSeriesMetadataChanged != nil {
					s.onSeriesMetadataChanged()
				}
			}
		}
	}
	return nil
}

func updateDueRatings(db *gorm.DB, ids []string, tmdbID int, cutoff time.Time, rating model.ContentRating) error {
	for batch := range slices.Chunk(ids, 500) {
		q := dueContentRatings(db.Session(&gorm.Session{}).Where("id IN ? AND tm_db_id = ?", batch, tmdbID), cutoff)
		// A successful lookup with no usable certificate can fill an empty field,
		// but should only advance the check date of an existing certificate.
		if slices.Contains(unratedCertificates, rating.OfficialRating) {
			preserve := q.Session(&gorm.Session{})
			if rating.OfficialRating == "" {
				preserve = preserve.Where("official_rating <> ''")
			} else {
				preserve = preserve.Where("official_rating NOT IN ?", unratedCertificates)
			}
			if err := preserve.UpdateColumn("content_rating_checked_at", rating.ContentRatingCheckedAt).Error; err != nil {
				return err
			}
		}
		if err := q.UpdateColumns(contentRatingUpdates(rating)).Error; err != nil {
			return err
		}
	}
	return nil
}
