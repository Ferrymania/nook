package service

import (
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

// Episodes reference the series UUID. Emby clients retain the original virtual ID.
func seriesMetadataStorageID(publicID string) string {
	if !strings.HasPrefix(publicID, embyVirtualSeriesPrefix) {
		return publicID
	}
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("nook:series-metadata:"+publicID)).String()
}

func seriesTitleKey(title string) string {
	name := strings.TrimSpace(embyEpisodeTitleRE.ReplaceAllString(strings.TrimSpace(title), ""))
	return strings.TrimSpace(embyYearSuffixRE.ReplaceAllString(name, ""))
}

func titleSeriesID(libraryID, title string) string {
	return stableEmbyID(embyVirtualSeriesPrefix, libraryID, seriesTitleKey(title))
}

func hasDerivedSeriesLink(m *model.Media) bool {
	return m.SeriesID != "" && m.SeriesID == seriesMetadataStorageID(titleSeriesID(m.LibraryID, m.Title))
}

// Only translate a link that we generated. An explicitly assigned series ID
// can also be a UUID and must survive a metadata refresh.
func scrapedSeriesPublicID(m *model.Media, title string) string {
	if strings.TrimSpace(m.SeriesID) != "" {
		current := titleSeriesID(m.LibraryID, m.Title)
		if m.SeriesID != seriesMetadataStorageID(current) {
			return m.SeriesID
		}
		if title == m.Title {
			return current
		}
	}
	return titleSeriesID(m.LibraryID, title)
}

func (s *ScraperService) saveScrapedSeriesMetadata(ctx context.Context, m *model.Media, match *Match, poster, backdrop string) error {
	id := seriesMetadataStorageID(scrapedSeriesPublicID(m, match.Title))
	existing, err := s.repo.Series.FindByID(ctx, id)
	if err != nil {
		return err
	}
	row := model.Series{Base: model.Base{ID: id}, LibraryID: m.LibraryID}
	if existing != nil {
		row = *existing
	}
	if match.ContentRatingCheckedAt != nil {
		row.ContentRating = match.ContentRating
	}
	row.Title, row.Year, row.Rating = match.Title, match.Year, match.Rating
	row.TMDbID, row.BangumiID = match.TMDbID, match.BangumiID
	row.DoubanID, row.TheTVDBID = match.DoubanID, match.TheTVDBID
	if strings.TrimSpace(match.Overview) != "" {
		row.Overview = match.Overview
	}
	if poster != "" {
		row.PosterURL = poster
	}
	// A failed/empty series image lookup must not promote a legacy episode still.
	if backdrop != "" && backdrop != m.EpisodeStillURL && !legacyTMDbEpisodeStill(m, backdrop) {
		row.BackdropURL = backdrop
	}
	if existing != nil && reflect.DeepEqual(*existing, row) {
		return nil
	}
	row.UpdatedAt = time.Now()
	if err := s.repo.Series.Upsert(ctx, &row); err != nil {
		return err
	}
	if s.onSeriesMetadataChanged != nil {
		s.onSeriesMetadataChanged()
	}
	return nil
}

func legacyTMDbEpisodeStill(m *model.Media, raw string) bool {
	return m != nil && m.TMDbID > 0 && (m.SeasonNum > 0 || m.EpisodeNum > 0) && strings.Contains(raw, "/w500/")
}

func seriesMetadataForGroups(ctx context.Context, repo *repository.Container, groups []embySeriesGroup) (map[string]model.Series, error) {
	ids := make([]string, 0, len(groups))
	for _, group := range groups {
		ids = append(ids, seriesMetadataStorageID(group.ID))
	}
	rows, err := repo.Series.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.Series, len(rows))
	for _, row := range rows {
		out[row.ID] = row
	}
	return out, nil
}

// Only update rows which still have the identity seen by the batch. A manual
// match may have completed in the meantime. Linking must not touch updated_at.
func setEpisodeSeries(ctx context.Context, repo *repository.Container, m *model.Media, ids []string, link string) error {
	q := repo.DB.WithContext(ctx).Model(&model.Media{}).
		Where("library_id = ? AND title = ? AND scrape_status = 'matched'", m.LibraryID, m.Title).
		Where("season_num > 0 OR episode_num > 0").
		Where("COALESCE(series_id, '') = ? AND COALESCE(tm_db_id, 0) = ?", m.SeriesID, m.TMDbID)
	if ids != nil {
		q = q.Where("id IN ?", ids)
	}
	return q.UpdateColumn("series_id", link).Error
}

// Reuse confirmed series for NFO imports and old rows. Scans are restricted
// to the changed batch. No network lookup is done here.
func linkLocalSeries(ctx context.Context, repo *repository.Container, ids []string) error {
	if ids != nil && len(ids) == 0 {
		return nil
	}
	var candidates []struct {
		model.Media
		ParentTitle   string
		ParentLibrary string
		targetID      string
	}
	q := repo.DB.WithContext(ctx).Model(&model.Media{}).
		Select("DISTINCT media.library_id, media.series_id, media.title, media.tm_db_id, parent.title AS parent_title, parent.library_id AS parent_library").
		Joins("LEFT JOIN series AS parent ON parent.id = media.series_id AND parent.deleted_at IS NULL").
		Where("media.scrape_status = 'matched' AND (media.season_num > 0 OR media.episode_num > 0)").
		Where("media.series_id IS NULL OR media.series_id = '' OR parent.title <> media.title OR parent.library_id <> media.library_id")
	if ids != nil {
		q = q.Where("media.id IN ?", ids)
	}
	if err := q.Find(&candidates).Error; err != nil || len(candidates) == 0 {
		return err
	}
	keys := make([]string, 0, len(candidates))
	for i := range candidates {
		row := &candidates[i]
		if row.SeriesID != "" && row.SeriesID != seriesMetadataStorageID(titleSeriesID(row.ParentLibrary, row.ParentTitle)) {
			continue // Preserve explicit series associations.
		}
		if name := seriesTitleKey(row.Title); name != "" {
			row.targetID = seriesMetadataStorageID(stableEmbyID(embyVirtualSeriesPrefix, row.LibraryID, name))
			keys = append(keys, row.targetID)
		} else if row.SeriesID != "" {
			// A title reduced to an episode number must use the path fallback.
			if err := setEpisodeSeries(ctx, repo, &row.Media, ids, ""); err != nil {
				return err
			}
		}
	}
	var parents []model.Series
	if len(keys) > 0 {
		if err := repo.DB.WithContext(ctx).Select("id, library_id, tm_db_id").Where("id IN ?", keys).Find(&parents).Error; err != nil {
			return err
		}
	}
	known := make(map[string]model.Series, len(parents))
	for _, parent := range parents {
		known[parent.ID] = parent
	}
	for i := range candidates {
		row := &candidates[i]
		if row.targetID == "" {
			continue
		}
		parent := known[row.targetID]
		link := ""
		if parent.LibraryID == row.LibraryID && (parent.TMDbID == 0 || row.TMDbID == 0 || parent.TMDbID == row.TMDbID) {
			link = parent.ID
		}
		if link != row.SeriesID {
			if err := setEpisodeSeries(ctx, repo, &row.Media, ids, link); err != nil {
				return err
			}
		}
	}
	return nil
}

// Repair links locally even when TMDb is disabled. Fetch only missing parent
// metadata using already-confirmed provider IDs.
func (s *ScraperService) backfillSeriesMetadata(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := linkLocalSeries(ctx, s.repo, nil); err != nil {
		s.log.Warn("series link backfill failed", zap.Error(err))
	}
	if s.tmdb == nil || !s.tmdb.Enabled() {
		return
	}
	var candidates []model.Media
	if err := s.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Select("library_id, series_id, title, tm_db_id").Distinct().
		Where("scrape_status = ? AND tm_db_id > 0 AND (season_num > 0 OR episode_num > 0)", "matched").
		Where("NOT EXISTS (SELECT 1 FROM series WHERE series.id = media.series_id AND series.deleted_at IS NULL)").
		Where("library_id IN (SELECT id FROM libraries WHERE deleted_at IS NULL AND LOWER(type) IN ('tv', 'anime', 'variety'))").
		Order("library_id, title, tm_db_id").Find(&candidates).Error; err != nil {
		s.log.Warn("series metadata backfill query failed", zap.Error(err))
		return
	}
	completed := 0
	for _, m := range candidates {
		if ctx.Err() != nil {
			break
		}
		if m.SeriesID == "" && seriesTitleKey(m.Title) == "" {
			continue
		}
		id := seriesMetadataStorageID(scrapedSeriesPublicID(&m, m.Title))
		existing, err := s.repo.Series.FindByID(ctx, id)
		if err != nil {
			s.log.Warn("series metadata backfill lookup failed", zap.Error(err))
			continue
		}
		if existing != nil {
			continue
		}
		lookupCtx, lookupCancel := context.WithTimeout(ctx, tmdbDetailsTimeout)
		match := s.manualTMDbMatchByIDForType(lookupCtx, m.TMDbID, "tv")
		lookupCancel()
		if match == nil {
			s.log.Warn("series metadata backfill provider lookup failed", zap.String("title", m.Title), zap.Int("tmdb_id", m.TMDbID))
			continue
		}
		// Keep the established grouping key/localized name, hence public IDs.
		match.Title = m.Title
		if err := s.saveScrapedSeriesMetadata(ctx, &m, match, match.PosterURL, match.BackdropURL); err != nil {
			s.log.Warn("series metadata backfill save failed", zap.Int("tmdb_id", m.TMDbID), zap.Error(err))
			continue
		}
		if m.SeriesID == "" {
			if err := setEpisodeSeries(ctx, s.repo, &m, nil, id); err != nil {
				s.log.Warn("link episodes to new series failed", zap.Error(err))
			}
		}
		completed++
		s.cache.invalidateLibraryMedia(m.LibraryID)
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
	if completed > 0 {
		s.log.Info("series metadata backfill completed", zap.Int("series_count", completed))
	}
}

func (s *MediaService) attachSeriesMetadataToCards(ctx context.Context, cards []SeriesCard) {
	ids := make([]string, 0, len(cards))
	for _, card := range cards {
		if card.IsSeries || card.Rep.SeasonNum > 0 || card.Rep.EpisodeNum > 0 || card.Rep.SeriesID != "" {
			ids = append(ids, seriesMetadataStorageID(scrapedSeriesPublicID(&card.Rep, card.Rep.Title)))
		}
	}
	rows, err := s.repo.Series.FindByIDs(ctx, ids)
	if err != nil {
		s.log.Warn("load series card metadata failed", zap.Error(err))
		return
	}
	byID := make(map[string]model.Series, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	for i := range cards {
		if !cards[i].IsSeries && cards[i].Rep.SeasonNum == 0 && cards[i].Rep.EpisodeNum == 0 && cards[i].Rep.SeriesID == "" {
			continue
		}
		m := &cards[i].Rep
		if row, ok := byID[seriesMetadataStorageID(scrapedSeriesPublicID(m, m.Title))]; ok {
			m.PosterURL, m.BackdropURL, m.Overview = row.PosterURL, row.BackdropURL, row.Overview
			m.Rating, m.Year = row.Rating, row.Year
		}
	}
}
